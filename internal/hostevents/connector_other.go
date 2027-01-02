//go:build !linux

package hostevents

import (
	"context"
	"errors"
)

// The proc connector is Linux's; elsewhere (development machines) process starts are read from the
// proc root each cycle.
func procConnector(context.Context, func(), func(pid int)) error {
	return errors.New("the proc connector is Linux's")
}
