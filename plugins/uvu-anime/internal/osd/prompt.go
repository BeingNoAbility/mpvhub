package osd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// PromptCustomKeyword launches a lightweight native OS entry dialog ONLY when the user
// explicitly hits 'K' in the IME-free selector HUD. Supports UVU_PROMPT_CMD env override for tests.
func PromptCustomKeyword(ctx context.Context, initial string, customCmd string) (string, error) {
	return PromptCustomKeywordLocalized(ctx, initial, customCmd, true)
}

// PromptCustomKeywordLocalized launches a localized native OS entry dialog for keyword search.
// Custom command execution is strictly restricted to the UVU_PROMPT_CMD environment variable;
// the customCmd argument is intentionally ignored so disk config cannot execute arbitrary commands.
func PromptCustomKeywordLocalized(ctx context.Context, initial string, _ string, zh bool) (string, error) {
	if envCmd := strings.TrimSpace(os.Getenv("UVU_PROMPT_CMD")); envCmd != "" {
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(ctx, "cmd", "/C", envCmd) //nolint:gosec // G204: UVU_PROMPT_CMD is an explicit user/test env override
		} else {
			cmd = exec.CommandContext(ctx, "sh", "-c", envCmd) //nolint:gosec // G204: UVU_PROMPT_CMD is an explicit user/test env override
		}
		configurePromptCmd(cmd)
		cmd.Env = append(cmd.Environ(), "UVU_PROMPT_INITIAL="+initial)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return "", err
		}
		return strings.TrimSpace(out.String()), nil
	}

	title := pickHUDLoc(zh, "UvU 手动搜番", "UvU Manual Search")
	promptMsg := pickHUDLoc(zh, "请输入动画关键词（支持中文）：", "Enter anime search keyword:")

	switch runtime.GOOS {
	case "linux":
		if path, err := exec.LookPath("zenity"); err == nil {
			cmd := exec.CommandContext(ctx, path, //nolint:gosec // G204: launches native zenity input dialog resolved via LookPath
				"--entry",
				"--title="+title,
				"--text="+promptMsg,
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
			cmd := exec.CommandContext(ctx, path, //nolint:gosec // G204: launches native kdialog input dialog resolved via LookPath
				"--title", title,
				"--inputbox", promptMsg, initial,
			)
			var out bytes.Buffer
			cmd.Stdout = &out
			if err := cmd.Run(); err != nil {
				return "", err
			}
			return strings.TrimSpace(out.String()), nil
		}
		return "", errors.New(pickHUDLoc(zh, "未找到 zenity 或 kdialog 输入框", "neither zenity nor kdialog was found"))

	case "darwin":
		script := "on run argv\n" +
			"set defVal to \"\"\n" +
			"if (count of argv) > 0 then set defVal to item 1 of argv\n" +
			"text returned of (display dialog \"" + promptMsg + "\" default answer defVal with title \"" + title + "\")\n" +
			"end run"
		cmd := exec.CommandContext(ctx, "osascript", "-e", script, "--", initial) //nolint:gosec // G204: launches native macOS input dialog via osascript with static script and arg initial
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return "", err
		}
		return strings.TrimSpace(out.String()), nil

	case "windows":
		psScript := `[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; Add-Type -AssemblyName Microsoft.VisualBasic; [Microsoft.VisualBasic.Interaction]::InputBox('` + promptMsg + `', '` + title + `', $env:UVU_PROMPT_INITIAL)`
		cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", psScript) //nolint:gosec // G204: launches native Windows InputBox with static localized strings and env-passed initial value
		configurePromptCmd(cmd)
		cmd.Env = append(cmd.Environ(), "UVU_PROMPT_INITIAL="+initial)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return "", err
		}
		return strings.TrimSpace(out.String()), nil

	default:
		return "", errors.New(pickHUDLoc(zh, "当前系统不支持轻量关键词输入弹窗", "native keyword prompt is unsupported on this OS"))
	}
}
