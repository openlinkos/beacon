// The machine a monitor names (targets.MachineBinding): the enrolled machine what it checks runs on, by its name and
// by the registration it was enrolled with. A machine removed, or added again under its name, is not the one named.

export type MachineBinding = { name: string; registration?: string }
export type EnrolledMachine = { name: string; registration?: string } // GET /machines: the registration for whoever may name it

// machineChange is what became of the machine since it was named: '' as it was, or as far as the reader may know.
export function machineChange(named: MachineBinding | undefined, machines: EnrolledMachine[] | undefined): '' | 'removed' | 'again' {
  if (!named || !machines) return ''
  const now = machines.find(m => m.name === named.name)
  if (!now) return 'removed'
  return named.registration && now.registration && named.registration !== now.registration ? 'again' : ''
}

// bindingOf names the machine as it is enrolled now, or none where the reader may not.
export function bindingOf(name: string, machines: EnrolledMachine[] | undefined): MachineBinding | undefined {
  const m = machines?.find(x => x.name === name && x.registration)
  return m && { name: m.name, registration: m.registration }
}

// namesMachine says whether a type of monitor checks something that runs on one machine: a group's members each name
// their own, and a domain's registration runs on none.
export const namesMachine = (type: string) => type !== 'group' && type !== 'rdap'
