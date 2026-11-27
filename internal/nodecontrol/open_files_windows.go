package nodecontrol

// OpenFileLimit is 0: Windows sets a process no such limit.
func OpenFileLimit() uint64 { return 0 }
