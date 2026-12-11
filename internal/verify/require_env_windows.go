//go:build windows

package verify

import "os"

func isExecutableFile(_ string, info os.FileInfo) bool {
	return info.Mode().IsRegular()
}
