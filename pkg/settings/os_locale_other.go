//go:build !windows

package settings

func detectPlatformLocale() string {
	return ""
}
