package store

// User groups, agents, people's accounts, notification channels and machine groups have a version, which
// moves with everything a save of the record would replace. Whoever saves what they read earlier names the
// version they read (if_version) and is refused with ErrConflict when it has moved: their save would undo
// what someone else changed meanwhile, such as access taken away. A record from before there were versions
// has version 0, which is checked like any other; no version named, nothing is checked.

// CheckVersion refuses a save made from another version of a record than version, the one it has now
// (ErrConflict). It is called in the transaction of the save.
func CheckVersion(ifVersion *int64, version int64) error {
	if ifVersion != nil && *ifVersion != version {
		return ErrConflict
	}
	return nil
}
