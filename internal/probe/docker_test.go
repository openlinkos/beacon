package probe

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The docker prober against a fake Engine API on a Unix socket in a temporary directory, and on TCP.

// fakeEngine answers GET /containers/{name}/json as an Engine would, by the container's name.
func fakeEngine(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutPrefix(r.URL.Path, "/containers/")
		name, ok2 := strings.CutSuffix(name, "/json")
		if r.Method != http.MethodGet || !ok || !ok2 || strings.Contains(name, "/") {
			t.Errorf("a request the probe should not make: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		state := map[string]string{
			"web":     `{"Status": "running", "Running": true, "Pid": 42, "ExitCode": 0}`,
			"api":     `{"Status": "running", "Running": true, "Health": {"Status": "healthy", "FailingStreak": 0}}`,
			"sick":    `{"Status": "running", "Running": true, "Health": {"Status": "unhealthy", "FailingStreak": 3}}`,
			"booting": `{"Status": "running", "Running": true, "Health": {"Status": "starting"}}`,
			"stopped": `{"Status": "exited", "Running": false, "ExitCode": 137}`,
			"paused":  `{"Status": "paused", "Running": true, "Paused": true}`,
			"looping": `{"Status": "restarting", "Running": true, "Restarting": true}`,
			"ancient": `{"Running": true}`,
		}
		switch s, known := state[name]; {
		case known:
			_, _ = io.WriteString(w, `{"Id": "4f66ad9a0b2e", "Name": "/`+name+`", "Config": {"Env": ["SECRET=x"]}, "State": `+s+`}`)
		case name == "locked":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"message": "this proxy allows no such request"}`)
		case name == "broken":
			_, _ = io.WriteString(w, `<html>`)
		case name == "failing":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"message": "the daemon is unwell"}`)
		case name == "slow":
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message": "No such container: `+name+`"}`)
		}
	}
}

// engineSocket serves the fake Engine on a Unix socket, at a path short enough for every system.
func engineSocket(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the Docker Engine's socket is a Unix socket")
	}
	dir, err := os.MkdirTemp("", "dk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "docker.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: fakeEngine(t), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return path
}

func TestDocker(t *testing.T) {
	sock := engineSocket(t)
	p := &Prober{DockerHost: "unix://" + sock}
	m := Module{Prober: "docker"}
	for target, reason := range map[string]string{
		"web":      "",
		"/web":     "",
		"api":      "",
		"ancient":  "",
		"sick":     ReasonUnhealthy,
		"booting":  ReasonUnhealthy,
		"stopped":  ReasonNotRunning,
		"paused":   ReasonNotRunning,
		"looping":  ReasonNotRunning,
		"gone":     ReasonNotFound,
		"locked":   ReasonAuth,
		"broken":   ReasonProtocol,
		"failing":  ReasonHTTPStatus,
		"../image": ReasonConfig,
		"a b":      ReasonConfig,
	} {
		r := runService(t, p, m, target)
		wantReason(t, target, r, reason)
		if target == "stopped" && (r.Detail != "the container is exited (exit code 137)" || !hasSample(r, "probe_docker_container_state", `state="exited"`, 1)) {
			t.Errorf("the state: %q %+v", r.Detail, r.Samples)
		}
		if target == "web" && !hasSample(r, "probe_docker_container_state", `state="running"`, 1) {
			t.Errorf("the state: %+v", r.Samples)
		}
	}
	slow := m
	slow.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "an Engine that does not answer", runService(t, p, slow, "slow"), ReasonTimeout)

	// the path alone names the socket too; no Engine there is connect
	wantReason(t, "the socket's path", runService(t, &Prober{DockerHost: sock}, m, "web"), "")
	wantReason(t, "no socket", runService(t, &Prober{DockerHost: "unix://" + sock + ".missing"}, m, "web"), ReasonConnect)
	wantReason(t, "a wrong address", runService(t, &Prober{DockerHost: "ftp://docker"}, m, "web"), ReasonConfig)
	if os.Geteuid() != 0 {
		if err := os.Chmod(sock, 0); err != nil {
			t.Fatal(err)
		}
		wantReason(t, "a socket the probe may not open", runService(t, p, m, "web"), ReasonConfig)
		_ = os.Chmod(sock, 0o600)
	}
}

func TestDockerTCP(t *testing.T) {
	srv := httptest.NewServer(fakeEngine(t))
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	m := Module{Prober: "docker"}
	wantReason(t, "a proxy on TCP", runService(t, &Prober{DockerHost: "tcp://" + addr}, m, "api"), "")
	wantReason(t, "http://", runService(t, &Prober{DockerHost: "http://" + addr}, m, "sick"), ReasonUnhealthy)
	srv.Close()
	wantReason(t, "nothing listening", runService(t, &Prober{DockerHost: "tcp://" + addr}, m, "api"), ReasonConnect)
	if m.check() != nil || m.Protocol() != 4 {
		t.Errorf("a docker module is of protocol 4: %d", m.Protocol())
	}
}

func TestDockerEndpoint(t *testing.T) {
	for host, want := range map[string]string{
		"unix:///var/run/docker.sock":     "unix /var/run/docker.sock",
		"/run/user/1000/docker.sock":      "unix /run/user/1000/docker.sock",
		"tcp://127.0.0.1:2375":            "tcp 127.0.0.1:2375",
		"http://[::1]:2375":               "tcp [::1]:2375",
		"tcp://127.0.0.1":                 "",
		"https://docker.example.com:2376": "",
		"unix://docker.sock":              "",
		"npipe:////./pipe/docker_engine":  "",
	} {
		network, addr, err := DockerEndpoint(host)
		if got := strings.TrimSpace(network + " " + addr); got != want || (want == "") != (err != nil) {
			t.Errorf("%s: %q %v", host, got, err)
		}
	}
	for name, ok := range map[string]bool{"web": true, "/web": true, "my_app.1-2": true, "4f66ad9a0b2e": true, "": false, "../x": false,
		"a/b": false, "-x": false, strings.Repeat("a", 256): false} {
		if ValidContainer(name) != ok {
			t.Errorf("ValidContainer(%q) = %v", name, !ok)
		}
	}
}
