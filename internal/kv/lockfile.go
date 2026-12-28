package kv

import "os"

// TryLock takes f as a lock for this process alone, without waiting, until f is closed or the process ends.
func TryLock(f *os.File) error { return lockExclusive(f) }
