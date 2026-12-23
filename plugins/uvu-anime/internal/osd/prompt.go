package osd

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
)

// PromptCustomKeyword launches a lightweight native OS entry dialog ONLY when the user
// explicitly hits 'K' in the IME-free selector HUD. Supports UVU_PROMPT_CMD override for tests.
func PromptCustomKeyword(ctx context.Context, initial string, customCmd string) (string, error) {
	if strings.TrimSpace(customCmd) != "" {
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(ctx, "cmd", "/C", customCmd)
		} else {
			cmd = exec.CommandContext(ctx, "sh", "-c", customCmd)
		}
		cmd.Env = append(cmd.Environ(), "UVU_PROMPT_INITIAL="+initial)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return "", err
		}
		return strings.TrimSpace(out.String()), nil
	}

	switch runtime.GOOS {
	case "linux":
		if path, err := exec.LookPath("zenity"); err == nil {
			cmd := exec.CommandContext(ctx, path,
				"--entry",
				"--title=UvU 手动搜番",
				"--text=请输入动画关键词（支持中文）：",
				"--entry-text="+initial,
			)
			var out bytes.Buffer
			cmd.Stdout = &out
			if err := cmd.Run(); err != nil {
				return "", err
			}
			return strings.TrimSpace(out.String()), nil
		}
		if path, err := exec.LookPath("kdialog"); err == nil {
			cmd := exec.CommandContext(ctx, path,
				"--title", "UvU 手动搜番",
				"--inputbox", "请输入动画关键词（支持中文）：", initial,
			)
			var out bytes.Buffer
			cmd.Stdout = &out
			if err := cmd.Run(); err != nil {
				return "", err
			}
			return strings.TrimSpace(out.String()), nil
		}
		return "", errors.New("未找到 zenity 或 kdialog 输入框")

	case "darwin":
		script := "on run argv\n" +
			"set defVal to \"\"\n" +
			"if (count of argv) > 0 then set defVal to item 1 of argv\n" +
			"text returned of (display dialog \"请输入动画关键词（支持中文）：\" default answer defVal with title \"UvU 手动搜番\")\n" +
			"end run"
		cmd := exec.CommandContext(ctx, "osascript", "-e", script, "--", initial)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return "", err
		}
		return strings.TrimSpace(out.String()), nil

	case "windows":
		psScript := `[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; Add-Type -AssemblyName Microsoft.VisualBasic; [Microsoft.VisualBasic.Interaction]::InputBox('请输入动画关键词（支持中文）：', 'UvU 手动搜番', $env:UVU_PROMPT_INITIAL)`
		cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", psScript)
		cmd.Env = append(cmd.Environ(), "UVU_PROMPT_INITIAL="+initial)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return "", err
		}
		return strings.TrimSpace(out.String()), nil

	default:
		return "", errors.New("当前系统不支持轻量关键词输入弹窗")
	}
}
