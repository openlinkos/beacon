package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// named lists the records of the database, as bucket/key, that name any of words.
func named(t *testing.T, s *Store, words ...string) []string {
	t.Helper()
	rows, err := s.db.Handle().Query("SELECT bucket, k, v FROM kv ORDER BY bucket, k")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var bucket string
		var k, v []byte
		if err := rows.Scan(&bucket, &k, &v); err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(words, func(w string) bool { return strings.Contains(string(k), w) || strings.Contains(string(v), w) }) {
			out = append(out, bucket+"/"+strings.ReplaceAll(string(k), "\x00", "|"))
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func putRecord(t *testing.T, s *Store, bucket []byte, key string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Update(func(tx kv.Tx) error { return tx.Put(bucket, []byte(key), b) }); err != nil {
		t.Fatal(err)
	}
}

// living gives zorro, an operator, and his agent sidekick a record of every kind the store keeps under a
// name. It returns the job he saved, and the secrets of his console session, a connection token and the
// agent's token.
func living(t *testing.T, s *Store, now time.Time) (job JobSchedule, session, connect, token string) {
	t.Helper()
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner(t, s, "olivia")
	a := invite(t, s, "zorro", "operator")
	_, err := s.RegisterMachine(Machine{Name: "web", Address: "192.0.2.10:22", User: "beacon"}, nil, "test")
	ok(err)
	_, err = s.CreateUserGroup(UserGroup{Name: "ops", Members: []string{"zorro", "olivia"}}, "olivia", nil)
	ok(err)
	_, err = s.CreateAgent(Agent{Name: "sidekick", Owner: "zorro", Preset: "operator", MachineAccess: AllAccess(), CreatedBy: "olivia"})
	ok(err)
	_, _, err = s.SaveAccessRule(AccessRule{Name: "All", Subjects: []Subject{{Kind: SubjectPerson, Name: "zorro"}, {Kind: SubjectAgent, Name: "sidekick"}, {Kind: SubjectPerson, Name: "olivia"}},
		Machines: MachineSelector{All: true}, Clusters: MachineSelector{All: true}, Databases: MachineSelector{All: true}}, 0, "olivia", "test", nil)
	ok(err)
	_, err = s.SetFavouriteMachine("zorro", "web", true)
	ok(err)
	_, job, err = s.SaveJobSchedule(JobSchedule{Name: "Rotate", Command: "logrotate", Machines: []string{"web"}, Every: 10, Enabled: true,
		Creator: "user:zorro", CreatorName: "zorro"}, 0, "olivia", "test", nil)
	ok(err)
	_, _, err = s.SaveJobSchedule(JobSchedule{Name: "Sweep", Command: "sweep", Machines: []string{"web"}, Every: 10, Enabled: true,
		Creator: "agent:sidekick", CreatorName: "zorro / sidekick", CreatorCred: "grant:grant"}, 0, "olivia", "test", nil)
	ok(err)
	session, _, err = s.CreateAccountSession(a, 24*time.Hour, SessionInfo{})
	ok(err)
	connect, _, err = s.CreateConnectToken(a, ConnectTarget{Kind: "machine", Machine: "web", Account: "beacon"}, time.Hour, 5, SessionInfo{}, nil)
	ok(err)
	token, _, err = s.CreateAgentToken("sidekick", 24*time.Hour, "olivia")
	ok(err)
	_, _, err = s.CreateResetLink("zorro", LinkMaker{Name: "olivia", Key: "user:olivia"})
	ok(err)
	_, _, err = s.CreateSignInChallenge("zorro", "code", false)
	ok(err)
	_, _, err = s.NewEmailCode("zorro", "sign-in", "x", "zorro@example.com")
	ok(err)
	_, _, err = s.CreateWebAuthnChallenge(WebAuthnChallenge{User: "zorro", Kind: "register"})
	ok(err)
	putRecord(t, s, bucketRemembered, "device", RememberedDevice{Hash: "device", User: "zorro", Created: now, Expires: now.Add(RememberFor)})
	putRecord(t, s, bucketLinks, "invitation", AccountLink{Hash: strings.Repeat("a", 64), Kind: LinkInvite, Role: "viewer", CreatedBy: "zorro", Maker: "user:zorro", Created: now, Expires: now.Add(time.Hour)})
	s.SetInputKey(inputKey(t, 1))
	askedBy(t, s, token, "zorro")
	script, _, err := s.CreateToken("script", []string{"status:read"}, 24*time.Hour, "olivia")
	ok(err)
	asked := askedBy(t, s, script, "zorro") // which others may answer once he is gone
	asked.By = "zorro"
	putRecord(t, s, bucketInputs, asked.ID, asked)
	putRecord(t, s, bucketGrants, "grant", Grant{ID: "grant", Agent: "sidekick", Client: "client", Created: now, Expires: now.Add(24 * time.Hour)})
	return job, session, connect, token
}

// TestNothingKeepsAName: once someone is removed, no record of the database names them or their agents,
// but for who made what: the class of things a later bearer of the name could have. A new kind of record
// that names people joins living.
func TestNothingKeepsAName(t *testing.T) {
	s, now := openTest(t)
	living(t, s, *now)
	if before := named(t, s, "zorro", "sidekick"); len(before) < 18 {
		t.Fatalf("not every kind of record is there: %q", before)
	}
	if _, _, err := s.DeleteAccount("zorro", nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range named(t, s, "zorro", "sidekick") {
		if !strings.HasPrefix(r, "job_schedules/") { // its creator_name
			t.Errorf("%s still names them", r)
		}
	}
}

// TestPersonNameGivenAgain: a person made under the name of one who was removed has nothing of theirs, nor
// has an agent: whether this version removed them, or an earlier one that left it behind.
func TestPersonNameGivenAgain(t *testing.T) {
	for _, how := range []string{"removed", "left behind"} {
		t.Run(how, func(t *testing.T) {
			s, now := openTest(t)
			job, session, connect, token := living(t, s, *now)
			if how == "removed" {
				if _, _, err := s.DeleteAccount("zorro", nil); err != nil {
					t.Fatal(err)
				}
			} else if err := s.db.Update(func(tx kv.Tx) error { // at the worst: their two records alone went
				return errors.Join(tx.Delete(bucketAccounts, []byte("zorro")), tx.Delete(bucketAgents, []byte("sidekick")))
			}); err != nil {
				t.Fatal(err)
			}
			*now = now.Add(time.Minute)
			invite(t, s, "zorro", "viewer")
			if _, err := s.CreateAgent(Agent{Name: "sidekick", Owner: "olivia", Preset: "readonly", CreatedBy: "olivia"}); err != nil {
				t.Fatal(err)
			}

			if got := s.FavouriteMachines("zorro"); len(got) != 0 {
				t.Errorf("favourite machines: %v", got)
			}
			if got := s.UserGroupsOf("zorro"); len(got) != 0 {
				t.Errorf("groups: %v", got)
			}
			if got := s.AccountSessions("zorro"); len(got) != 0 {
				t.Errorf("sessions: %+v", got)
			}
			if _, err := s.ConsoleSessionByID(session); err == nil {
				t.Error("the console session still works")
			}
			if _, _, why := s.UseConnectToken(connect, "beacon@web"); why == "" {
				t.Error("the connection token still signs in")
			}
			if _, ok := s.Authenticate(token); ok {
				t.Error("the agent's token still works")
			}
			if got := s.ResetLinks(); len(got) != 0 {
				t.Errorf("reset links: %+v", got)
			}
			p, _ := s.AccountPrincipal("zorro")
			web, _ := s.Machine("web")
			for _, r := range p.RulesFor(web) { // the rule for everyone is theirs as anyone's
				if r.ID != EveryoneRuleID {
					t.Errorf("they reach web by the other's rule: %+v", r)
				}
			}
			got, _ := s.JobSchedule(job.ID)
			if got.Creator == p.Key() || got.Enabled || !got.Next.IsZero() || got.CreatorName != "zorro" {
				t.Errorf("the job runs as them: %+v", got)
			}
			for _, j := range s.JobSchedules() {
				if j.Creator != noCreator || j.CreatorCred != "" || j.Enabled {
					t.Errorf("a job is still someone's: %+v", j)
				}
			}
			if due := s.DueSchedules(now.Add(time.Hour)); len(due) != 0 {
				t.Errorf("due: %+v", due)
			}
			for _, r := range named(t, s, "zorro", "sidekick") {
				if b, _, _ := strings.Cut(r, "/"); !slices.Contains([]string{"accounts", "agents", "job_schedules"}, b) {
					t.Errorf("%s names them", r)
				}
			}
		})
	}
}

// TestRemovalIsOneChange: when a removal cannot be recorded, the person and their agents keep everything.
func TestRemovalIsOneChange(t *testing.T) {
	s, now := openTest(t)
	_, session, _, token := living(t, s, *now)
	before := named(t, s, "zorro", "sidekick")
	rename := func(from, to string) {
		t.Helper()
		if _, err := s.db.WriteHandle().Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
			t.Fatal(err)
		}
	}
	rename("audit_events", "audit_events_away")
	_, _, err := s.DeleteAccount("zorro", func(Account, []string) []AuditEntry { return []AuditEntry{{Action: "user_delete", Target: "zorro"}} })
	rename("audit_events_away", "audit_events")
	if !errors.Is(err, ErrUnrecorded) {
		t.Fatal(err)
	}
	if after := named(t, s, "zorro", "sidekick"); !slices.Equal(before, after) {
		t.Errorf("before %q, after %q", before, after)
	}
	if _, err := s.ConsoleSessionByID(session); err != nil {
		t.Error(err)
	}
	if _, ok := s.Authenticate(token); !ok {
		t.Error("the agent's token is gone")
	}
}

// TestDid: a run of a job started before an account was made is not its bearer's, though it has their key.
func TestDid(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "olivia")
	invite(t, s, "zorro", "operator")
	started := *now
	if p, _ := s.AccountPrincipal("zorro"); !p.Did("user:zorro", started) || p.Did("user:olivia", started) {
		t.Error("what zorro did")
	}
	if _, _, err := s.DeleteAccount("zorro", nil); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	invite(t, s, "zorro", "operator")
	if p, _ := s.AccountPrincipal("zorro"); p.Did("user:zorro", started) || !p.Did("user:zorro", *now) {
		t.Error("what the zorro before did")
	}
}
