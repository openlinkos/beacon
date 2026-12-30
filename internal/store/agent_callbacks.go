package store

import (
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// bucketAgentCallbacks holds the agents' activity callbacks (activity.go in package bridge) by the agent's
// name. The secret is apart from the agent's own record, which is read in many places, and sealed.
var bucketAgentCallbacks = []byte("agent-callbacks")

// AgentCallback is where Beacon sends an agent what was recorded, and how far it got.
type AgentCallback struct {
	Agent  string    `json:"agent"`
	Made   time.Time `json:"made"` // when the agent was made: another of the same name does not take it over
	ID     string    `json:"id"`   // of this setting; anew each time it is set
	URL    string    `json:"url"`
	Kinds  []string  `json:"kinds"`
	Sealed []byte    `json:"sealed"` // the secret its calls are signed with, sealed (SealedFor)
	// Version counts how often it was set since there was none, for a change that says which one it was read as.
	Version int64     `json:"version"`
	SetBy   string    `json:"set_by"`
	SetAt   time.Time `json:"set_at"`

	After string `json:"after"` // the place it was sent everything up to: the Resume of its last call

	LastAt      time.Time `json:"last_at,omitzero"`      // of the last call that was answered well
	FailedSince time.Time `json:"failed_since,omitzero"` // of the first call that failed since; zero: none
	Error       string    `json:"error,omitempty"`
}

// SealedFor is what the secret is sealed for: this agent, not another of its name.
func (c AgentCallback) SealedFor() string {
	return "agent-callback/" + c.Agent + "/" + c.Made.UTC().Format(time.RFC3339Nano)
}

func getAgentCallback(tx kv.Tx, agent string) (AgentCallback, bool) {
	var c AgentCallback
	if v := tx.Get(bucketAgentCallbacks, []byte(agent)); v == nil || json.Unmarshal(v, &c) != nil {
		return AgentCallback{}, false
	}
	c.Version = max(c.Version, 1) // one set before it was counted
	a, ok := getAgent(tx, agent)
	return c, ok && a.Created.Equal(c.Made)
}

func putAgentCallback(tx kv.Tx, c AgentCallback) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return tx.Put(bucketAgentCallbacks, []byte(c.Agent), b)
}

// AgentCallback is the activity callback of an agent.
func (s *Store) AgentCallback(agent string) (AgentCallback, bool) {
	var c AgentCallback
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		c, ok = getAgentCallback(tx, agent)
		return nil
	})
	if !ok { // that of an agent before it, perhaps
		return AgentCallback{}, false
	}
	return c, true
}

// AgentCallbacks are the activity callbacks of the agents that are not disabled, by the agent's name.
func (s *Store) AgentCallbacks() []AgentCallback {
	var out []AgentCallback
	_ = s.db.View(func(tx kv.Tx) error {
		var names []string
		tx.Range(bucketAgentCallbacks, kv.Range{}, func(k, _ []byte) bool {
			names = append(names, string(k))
			return true
		})
		for _, name := range names {
			if a, ok := getAgent(tx, name); !ok || a.Disabled {
				continue
			}
			if c, ok := getAgentCallback(tx, name); ok {
				out = append(out, c)
			}
		}
		return nil
	})
	return out
}

// SetAgentCallback sets the activity callback of the agent, or with change returning nil takes it away, and
// writes audit in the same transaction. change is given the agent as it is now and the callback it has (nil:
// none). While someone gives a value for it, it is not taken away, as its versions would begin anew (Hold).
func (s *Store) SetAgentCallback(agent string, change func(a Agent, had *AgentCallback) (*AgentCallback, error), audit AuditEntry) error {
	return s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAgent(tx, agent)
		if !ok {
			return ErrNotFound
		}
		var had *AgentCallback
		if c, ok := getAgentCallback(tx, agent); ok {
			had = &c
		}
		next, err := change(a, had)
		if err != nil {
			return err
		}
		if next == nil {
			if err = s.unheld(AgentHold(agent)); err == nil {
				err = tx.Delete(bucketAgentCallbacks, []byte(agent))
			}
		} else {
			next.Agent, next.Made, next.Kinds, next.Version = a.Name, a.Created, slices.Clone(next.Kinds), 1
			if had != nil {
				next.Version = had.Version + 1
			}
			err = putAgentCallback(tx, *next)
		}
		if err != nil {
			return err
		}
		return s.appendRecords(raw, []AuditEntry{audit})
	})
}

// AgentCallbackWent notes how a call of c went, unless it was set anew, or taken away, meanwhile.
func (s *Store) AgentCallbackWent(c AgentCallback, went func(*AgentCallback)) error {
	return s.db.Update(func(tx kv.Tx) error {
		now, ok := getAgentCallback(tx, c.Agent)
		if !ok || now.ID != c.ID {
			return nil
		}
		went(&now)
		return putAgentCallback(tx, now)
	})
}
