//go:build windows

package omnpkg

import (
	"math"

	"golang.org/x/sys/windows"
)

// freeBytesOS asks GetDiskFreeSpaceEx for the bytes available to the
// calling user (quotas included).
func freeBytesOS(dir string) (int64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var avail, total, totalFree uint64
	if err = windows.GetDiskFreeSpaceEx(p, &avail, &total, &totalFree); err != nil {
		return 0, err
	}
	if avail > math.MaxInt64 {
		return math.MaxInt64, nil
	}
	return int64(avail), nil
}
