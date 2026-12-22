package osd

import (
	"errors"
	"os/exec"
	"runtime"

	"github.com/BeingNoAbility/uvu-mpv-plugin/daemon/bangumi"
)

// OpenExternalURL opens a strictly validated http(s) URL in the OS default browser
// without blocking the daemon event loop.
func OpenExternalURL(rawURL string) error {
	safe := bangumi.SafeRemoteURL(rawURL)
	if safe == "" {
		return errors.New("无效的外部链接")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		cmd = exec.Command("xdg-open", safe)
	case "darwin":
		cmd = exec.Command("open", safe)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", safe)
	default:
		return errors.New("当前系统不支持打开外部浏览器")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
