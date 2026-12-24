// The film's machine: a Linux of its own in Apple's Virtualization framework, for a Mac without one.
//
//   machine DIR PORT:GUEST_PORT…     DIR has disk.raw and seed.iso; console.log is written there
//
// A port of the machine is open on this computer (127.0.0.1:PORT) while something on the machine listens on it, and
// closed while nothing does: who connects to a service that is down is refused, as anywhere. ports.py on the machine
// says which are open and passes the connections on, over a virtio socket.
import Foundation
import Virtualization

setvbuf(stdout, nil, _IOLBF, 0)
signal(SIGPIPE, SIG_IGN)
let dir = URL(fileURLWithPath: CommandLine.arguments[1])
let ports = CommandLine.arguments.dropFirst(2).map { $0.split(separator: ":").map { UInt32($0)! } }

let config = VZVirtualMachineConfiguration()
config.cpuCount = 2
config.memorySize = 1536 << 20
let vars = dir.appendingPathComponent("efi.vars")
let boot = VZEFIBootLoader()
boot.variableStore = FileManager.default.fileExists(atPath: vars.path) ? VZEFIVariableStore(url: vars) : try VZEFIVariableStore(creatingVariableStoreAt: vars)
config.bootLoader = boot
config.platform = VZGenericPlatformConfiguration()
config.storageDevices = try [("disk.raw", false), ("seed.iso", true)].map {
	VZVirtioBlockDeviceConfiguration(attachment: try VZDiskImageStorageDeviceAttachment(url: dir.appendingPathComponent($0.0), readOnly: $0.1))
}
let net = VZVirtioNetworkDeviceConfiguration()
net.attachment = VZNATNetworkDeviceAttachment() // out only, for its packages
config.networkDevices = [net]
config.entropyDevices = [VZVirtioEntropyDeviceConfiguration()]
config.socketDevices = [VZVirtioSocketDeviceConfiguration()]
let console = VZVirtioConsoleDeviceSerialPortConfiguration()
console.attachment = try VZFileSerialPortAttachment(url: dir.appendingPathComponent("console.log"), append: false)
config.serialPorts = [console]
try config.validate()

let machine = VZVirtualMachine(configuration: config)
let device = { machine.socketDevices[0] as! VZVirtioSocketDevice }

// dial connects to a port of the machine; the connection is kept with its descriptor until that is closed.
func dial(_ port: UInt32, _ then: @escaping (VZVirtioSocketConnection?) -> Void) {
	DispatchQueue.main.async { device().connect(toPort: port) { if case .success(let c) = $0 { then(c) } else { then(nil) } } }
}

func pass(_ from: Int32, _ to: Int32) {
	var buffer = [UInt8](repeating: 0, count: 1 << 16)
	while true {
		let n = read(from, &buffer, buffer.count)
		if n <= 0 { break }
		var sent = 0
		while sent < n {
			let m = buffer[sent..<n].withUnsafeBytes { write(to, $0.baseAddress!, $0.count) }
			if m <= 0 { return }
			sent += m
		}
	}
	shutdown(to, SHUT_WR)
}

func serve(_ listener: Int32, _ port: UInt32) {
	Thread.detachNewThread {
		while true {
			let client = accept(listener, nil, nil)
			if client < 0 { return }
			dial(port) { connection in
				guard let connection else { close(client); return }
				Thread.detachNewThread {
					let done = DispatchSemaphore(value: 0)
					Thread.detachNewThread { pass(client, connection.fileDescriptor); done.signal() }
					pass(connection.fileDescriptor, client)
					done.wait()
					close(client)
					connection.close()
				}
			}
		}
	}
}

var listeners: [UInt32: Int32] = [:]
func open(_ here: UInt32, _ port: UInt32) {
	let s = socket(AF_INET, SOCK_STREAM, 0)
	var yes: Int32 = 1
	setsockopt(s, SOL_SOCKET, SO_REUSEADDR, &yes, 4)
	var a = sockaddr_in(sin_len: 16, sin_family: sa_family_t(AF_INET), sin_port: in_port_t(here).bigEndian, sin_addr: in_addr(s_addr: inet_addr("127.0.0.1")), sin_zero: (0, 0, 0, 0, 0, 0, 0, 0))
	let bound = withUnsafePointer(to: &a) { $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { bind(s, $0, 16) } }
	guard bound == 0, listen(s, 64) == 0 else { print("port \(here) is taken"); close(s); return }
	listeners[port] = s
	serve(s, port)
}

// follow reads the ports the machine listens on, a line each time they change.
func follow() {
	dial(1) { connection in
		guard let connection else { DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { follow() }; return }
		Thread.detachNewThread {
			let lines = fdopen(dup(connection.fileDescriptor), "r")!
			var line: UnsafeMutablePointer<CChar>?
			var room = 0
			while getline(&line, &room, lines) > 0 {
				let up = Set(String(cString: line!).split(whereSeparator: \.isWhitespace).compactMap { UInt32($0) })
				DispatchQueue.main.sync {
					for p in ports {
						if up.contains(p[1]), listeners[p[1]] == nil { open(p[0], p[1]) }
						if !up.contains(p[1]), let s = listeners.removeValue(forKey: p[1]) { shutdown(s, SHUT_RDWR); close(s) }
					}
				}
			}
			connection.close()
			DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { follow() }
		}
	}
}

class Watch: NSObject, VZVirtualMachineDelegate {
	func guestDidStop(_: VZVirtualMachine) { exit(0) }
	func virtualMachine(_: VZVirtualMachine, didStopWithError error: Error) { print(error); exit(1) }
}
let watch = Watch()
machine.delegate = watch
machine.start { result in
	if case .failure(let error) = result { print(error); exit(1) }
	print("started")
	follow()
}
RunLoop.main.run()
