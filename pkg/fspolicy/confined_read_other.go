//go:build !linux && !darwin

package fspolicy

import "os"

func openMount(root, name, home string, info os.FileInfo, _ bool) (*os.File, error) {
	return openPortableMount(root, name, home, info)
}
