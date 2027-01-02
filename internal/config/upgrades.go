package config

import (
	"encoding/json"
	"slices"
)

// Once-only changes to the settings an installation stored under an earlier version. Config.Upgrades counts
// those it has had: a new installation starts with all of them, a stored one gets the rest when it is opened,
// and nobody sets the count, so that none is made twice and a person's later choice stands.

// settingsUpgrades is how many there are.
const settingsUpgrades = 1

var (
	// groupByBefore is what routing.group_by was on every installation up to rc.83, unless somebody changed it.
	groupByBefore = []string{"alertname", "service"}
	// groupByDefault groups an alert about a machine apart from the same alert about another: each is an
	// alert of its own, with its own notification, its own acknowledgement and its own call to a healing
	// rule. An alert without the label machine is grouped as before.
	groupByDefault = []string{"alertname", "service", "machine"}
)

// upgradeStored makes the once-only changes that stored settings have not had, and answers what it did, for
// the audit log; empty for nothing.
func upgradeStored(c *Config) (did string) {
	if c.Upgrades < 1 {
		// 1: routing.group_by gains machine, where it is still the default of before. Routes that group by
		// labels of their own keep them, and so does a group_by somebody chose.
		if slices.Equal(c.Routing.GroupBy, groupByBefore) {
			c.Routing.GroupBy = slices.Clone(groupByDefault)
			did = "routing.group_by is alertname, service, machine: an alert about a machine is an alert of its own"
		}
	}
	if c.Upgrades < settingsUpgrades {
		c.Upgrades = settingsUpgrades
		if did == "" {
			did = "settings of an earlier version read"
		}
	}
	return did
}

// upgradedBody is the stored settings with what upgradeStored changed in c, and everything else as it was
// stored, keys this version no longer has included.
func upgradedBody(stored []byte, c Config) ([]byte, error) {
	var body, routing map[string]json.RawMessage
	if err := json.Unmarshal(stored, &body); err != nil {
		return nil, err
	}
	if raw, ok := body["routing"]; ok {
		if err := json.Unmarshal(raw, &routing); err != nil {
			return nil, err
		}
	}
	if routing == nil {
		routing = map[string]json.RawMessage{}
	}
	var err error
	if routing["group_by"], err = json.Marshal(c.Routing.GroupBy); err != nil {
		return nil, err
	}
	if body["routing"], err = json.Marshal(routing); err != nil {
		return nil, err
	}
	if body["upgrades"], err = json.Marshal(c.Upgrades); err != nil {
		return nil, err
	}
	return json.Marshal(body)
}
