package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// The one-time moves that took the bastion's controls out, each done once (a meta key marks it) and in
// the audit log in the same transaction. Beacon records what people and agents do rather than blocking
// it: reach is decided by who may use what (access_rules.go).

// bucketCommandRules held the command rules, which blocked or flagged commands by pattern. They are gone;
// the bucket is kept so that an older database copied in (migrate.go) brings them to be dropped and
// recorded here.
var bucketCommandRules = []byte("command_rules")

var metaCommandRulesDropped = []byte("command_rules_dropped_v1")

// droppedCommandRule is what the audit entry says of a command rule removed.
type droppedCommandRule struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Pattern  string `json:"pattern"`
	Action   string `json:"action"`
	Priority int    `json:"priority"`
	Disabled bool   `json:"disabled,omitempty"`
}

// dropCommandRules removes the command rules, once, with one audit entry naming each rule removed. The
// records of commands they blocked or flagged stay as they were.
func (s *Store) dropCommandRules() error {
	now := s.now().UTC()
	return s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if tx.Get(bucketMeta, metaCommandRulesDropped) != nil {
			return nil
		}
		var keys [][]byte
		var gone []droppedCommandRule
		tx.Range(bucketCommandRules, kv.Range{}, func(k, v []byte) bool {
			keys = append(keys, bytesClone(k))
			var r droppedCommandRule
			if json.Unmarshal(v, &r) != nil {
				r = droppedCommandRule{ID: string(k), Name: "(unreadable)"}
			}
			gone = append(gone, r)
			return true
		})
		for _, k := range keys {
			if err := tx.Delete(bucketCommandRules, k); err != nil {
				return err
			}
		}
		if len(gone) > 0 {
			slices.SortFunc(gone, func(a, b droppedCommandRule) int { return a.Priority - b.Priority })
			words := make([]string, 0, len(gone))
			for _, r := range gone {
				w := fmt.Sprintf("%s %q: %s /%s/ priority %d", r.ID, r.Name, r.Action, r.Pattern, r.Priority)
				if r.Disabled {
					w += " (disabled)"
				}
				words = append(words, w)
			}
			if err := s.audit.AppendTx(raw, &events.Event{Time: now, Actor: "beacon", Via: "migration", Action: "command_rules_remove",
				Object: "command_rules", Detail: fmt.Sprintf("command rules removed (%d): %s", len(gone), strings.Join(words, "; "))}); err != nil {
				return err
			}
		}
		return tx.Put(bucketMeta, metaCommandRulesDropped, []byte(now.Format(time.RFC3339Nano)))
	})
}
