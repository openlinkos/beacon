package bridge

import (
	"errors"
	"fmt"
)

// ErrUnrecorded means a change that gives access was undone, or never made, because its audit entry
// could not be written: access is never given without a record. The entry is written in the change's own
// transaction (store.Record). A change that takes access away goes ahead whatever the audit log says: its
// failure is logged and counted (store.OnAuditFailure).
var ErrUnrecorded = errors.New("the audit log cannot be written now, so nothing was changed; try again once it can")

// unrecorded is the refusal of a change, action on target, that was not made without its record.
func unrecorded(action, target string) error {
	return fmt.Errorf("%w (%s %s)", ErrUnrecorded, action, target)
}
