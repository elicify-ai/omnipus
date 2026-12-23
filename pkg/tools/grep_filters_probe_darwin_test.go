// The tests' OWN independent birth-time probe (16.2 T-I-04's rule, reused
// for BS-33's created rows): it never touches the product. Darwin variant.

//go:build darwin

package tools

import "syscall"

func probeBirthTimeGrep(path string) bool {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return false
	}
	return st.Birthtimespec.Sec > 0
}
