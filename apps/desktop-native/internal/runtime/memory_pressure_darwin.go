package runtime

import "golang.org/x/sys/unix"

// systemMemoryPressure reports a warning or critical memory pressure level.
func systemMemoryPressure() bool {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	return err == nil && level >= 2
}
