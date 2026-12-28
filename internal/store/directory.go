package store

// The directory is what an agent's person sees or uses and the agent was not given, by name, so that the agent finds
// it and asks for it (access_requests.go) instead of asking its person in chat. A person shows it to an agent of
// theirs (Agent.Directory); nobody else's names are in it, and nothing in it can be used. These are the clusters and
// the databases; the vault's items are package vault's (directory.go there), and every machine is in the list of
// machines as it is.

// Named is a cluster or a database of the directory.
type Named struct {
	Name   string `json:"name"`
	Engine string `json:"engine,omitempty"` // a database's
}

// Directory is what p, an agent that is shown it, may ask for (WantAccess).
type Directory struct {
	Clusters  []Named `json:"clusters,omitempty"`
	Databases []Named `json:"databases,omitempty"`
}

// Directory reads what p may ask for now: nothing unless p is an agent whose person shows it the directory.
func (s *Store) Directory(p Principal) (d Directory) {
	a, ok := s.Agent(p.Agent)
	if !ok || !a.Directory || a.Owner != p.User {
		return d
	}
	person, ok := s.AccountPrincipal(a.Owner)
	has, known := s.AgentPrincipal(a.Name) // the agent itself, where p is a sign-in that does less
	if !ok || !known {
		return d
	}
	for _, c := range s.Clusters() {
		if person.UsesCluster(c) && !has.UsesCluster(c) {
			d.Clusters = append(d.Clusters, Named{Name: c.Name})
		}
	}
	for _, b := range s.Databases() {
		if len(person.DatabaseAccounts(b)) > 0 && len(has.DatabaseAccounts(b)) == 0 {
			d.Databases = append(d.Databases, Named{Name: b.Name, Engine: b.Engine})
		}
	}
	return d
}

// DirectoryHint says how an agent whose person is called person comes to see the directory, while it does not.
func DirectoryHint(person string) string {
	return "you are not shown the names of what " + person + " has and you were not given: ask for that with request_access and directory (POST /api/v1/access-requests), " +
		"or have " + person + " change Visibility on your page in the console"
}
