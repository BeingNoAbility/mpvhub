package mpvconf

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

// DoctorFinding is one read-only diagnostic check item produced by Config Doctor.
type DoctorFinding struct {
	ID            string            `json:"id"`
	RuleCode      string            `json:"ruleCode,omitempty"`
	Severity      string            `json:"severity"` // error | warning | info
	Title         string            `json:"title"`
	TitleEN       string            `json:"titleEn,omitempty"`
	Detail        string            `json:"detail"`
	DetailEN      string            `json:"detailEn,omitempty"`
	Source        string            `json:"source,omitempty"` // e.g. "mpv.conf:L12"
	Ignored       bool              `json:"ignored,omitempty"`
	FixSummary    string            `json:"fixSummary,omitempty"`
	FixSummaryEN  string            `json:"fixSummaryEn,omitempty"`
	FixOptions    map[string]string `json:"fixOptions,omitempty"`
	FixShadowedBy string            `json:"fixShadowedBy,omitempty"`
}

// DoctorOptions configures optional read-only diagnostic behavior for RunDoctorWithOptions.
type DoctorOptions struct {
	Locale string // BCP-47 tag (e.g. "zh-CN", "en"); gates locale-specific hints like Rule 7
}

// DoctorReport is the complete zero-write Config Doctor result.
type DoctorReport struct {
	ConfigDir        string               `json:"configDir"`
	MpvFound         bool                 `json:"mpvFound,omitempty"`
	MpvVersion       string               `json:"mpvVersion,omitempty"`
	ErrorCount       int                  `json:"errorCount"`
	WarningCount     int                  `json:"warningCount"`
	InfoCount        int                  `json:"infoCount"`
	Findings         []DoctorFinding      `json:"findings"`
	DryRun           *mpvenv.DryRunResult `json:"dryRun,omitempty"`
	IgnoredIDs       []string             `json:"ignoredIds,omitempty"`
	InstalledScripts []string             `json:"installedScripts,omitempty"`
}

func doctorIgnorePath(mpvConfigDir string) string {
	return filepath.Join(mpvConfigDir, ".mpvhub", "doctor-ignore.json")
}

// LoadDoctorIgnores reads persisted ignored finding IDs from ~~/.mpvhub/doctor-ignore.json.
func LoadDoctorIgnores(mpvConfigDir string) map[string]bool {
	out := make(map[string]bool)
	if mpvConfigDir == "" {
		return out
	}
	raw, err := os.ReadFile(doctorIgnorePath(mpvConfigDir))
	if err != nil {
		return out
	}
	var ids []string
	if json.Unmarshal(raw, &ids) == nil {
		for _, id := range ids {
			if strings.TrimSpace(id) != "" {
				out[id] = true
			}
		}
	}
	return out
}

// SaveDoctorIgnores persists ignored finding IDs atomically into ~~/.mpvhub/doctor-ignore.json.
func SaveDoctorIgnores(mpvConfigDir string, ids []string) error {
	if mpvConfigDir == "" {
		return fmt.Errorf("empty mpvConfigDir")
	}
	seen := make(map[string]bool)
	var clean []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	sort.Strings(clean)
	raw, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		return err
	}
	_, err = AtomicWriteFile(doctorIgnorePath(mpvConfigDir), append(raw, '\n'))
	return err
}

func isZhLocale(loc string) bool {
	l := strings.ToLower(strings.TrimSpace(loc))
	return l == "zh" || strings.HasPrefix(l, "zh-") || strings.HasPrefix(l, "zh_")
}

// RunDoctor performs a 100% read-only health check on mpvConfigDir and local mpv capabilities.
// It NEVER modifies any user configuration file.
func RunDoctor(ctx context.Context, env mpvenv.EnvInfo, caps *mpvenv.Capabilities) DoctorReport {
	return RunDoctorWithOptions(ctx, env, caps, DoctorOptions{})
}

// RunDoctorWithOptions performs a 100% read-only health check on mpvConfigDir and local mpv
// capabilities with explicit options (such as active UI/CLI locale). It NEVER modifies user files.
func RunDoctorWithOptions(ctx context.Context, env mpvenv.EnvInfo, caps *mpvenv.Capabilities, opts DoctorOptions) DoctorReport {
	rep := DoctorReport{
		ConfigDir: env.ConfigDir,
		MpvFound:  env.MpvFound || (caps != nil && (caps.Version != "" || caps.VersionLine != "" || len(caps.Options) > 0 || caps.OptionCount > 0)),
	}
	if caps != nil {
		rep.MpvVersion = caps.Version
	}
	ignores := LoadDoctorIgnores(env.ConfigDir)
	for id := range ignores {
		rep.IgnoredIDs = append(rep.IgnoredIDs, id)
	}
	sort.Strings(rep.IgnoredIDs)

	var findings []DoctorFinding
	add := func(f DoctorFinding) {
		f.Ignored = ignores[f.ID]
		findings = append(findings, f)
	}

	checkDoctorEnvFindings(env, caps, add)

	mpvConfPath := filepath.Join(env.ConfigDir, "mpv.conf")
	managedPath := filepath.Join(env.ConfigDir, filepath.FromSlash(ManagedRelPath))
	userRaw, _, _ := ReadFileWithRevision(mpvConfPath)
	managedRaw, _, _ := ReadFileWithRevision(managedPath)

	userEntries, _ := ParseMpvConf(userRaw)
	managedState := ParseManagedMpvConf(managedRaw)
	eff, userLoc, managedEff, userAfter := buildEffectiveDoctorOptions(userEntries, managedState)

	checkPostAnchorOverrides(userAfter, managedEff, add)

	var hasCustomOSC string
	rep.InstalledScripts, hasCustomOSC = scanDoctorInstalledScripts(env.ConfigDir)

	checkDoctorOptionRules(eff, userLoc, userAfter, hasCustomOSC, opts, add)
	checkDoctorSymlink(mpvConfPath, add)
	rep.DryRun = checkDoctorDryRun(ctx, env, userRaw, managedRaw, add)
	checkDoctorSystemDeps(env.ConfigDir, add)

	for _, f := range findings {
		if f.Ignored {
			continue
		}
		switch f.Severity {
		case "error":
			rep.ErrorCount++
		case "warning":
			rep.WarningCount++
		default:
			rep.InfoCount++
		}
	}
	rep.Findings = findings
	return rep
}

const (
	minSupportedMpvMajor = 0
	minSupportedMpvMinor = 37
	minSupportedMpvPatch = 0
)

var reMpvVersionTriple = regexp.MustCompile(`^v?(\d+)\.(\d+)(?:\.(\d+))?`)

func isBelowMinMpvVersion(raw string) bool {
	m := reMpvVersionTriple.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return false
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	pat := 0
	var err3 error
	if m[3] != "" {
		pat, err3 = strconv.Atoi(m[3])
	}
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	if maj != minSupportedMpvMajor {
		return maj < minSupportedMpvMajor
	}
	if min != minSupportedMpvMinor {
		return min < minSupportedMpvMinor
	}
	return pat < minSupportedMpvPatch
}

func checkDoctorEnvFindings(env mpvenv.EnvInfo, caps *mpvenv.Capabilities, add func(DoctorFinding)) {
	if !env.MpvFound {
		add(DoctorFinding{
			ID:       "mpv-not-found",
			RuleCode: "mpv-not-found",
			Severity: "error",
			Title:    "未检测到 mpv 可执行文件",
			TitleEN:  "mpv executable not found",
			Detail:   "系统 PATH 中未找到 mpv，无法执行能力自省与配置 Dry-run 校验。请安装原版 mpv 或设置 MPV_BIN 环境变量。",
			DetailEN: "mpv was not found in PATH, so capability introspection and config Dry-run verification cannot run. Install upstream mpv or set MPV_BIN.",
		})
	}
	if caps != nil && strings.TrimSpace(caps.Version) != "" && isBelowMinMpvVersion(caps.Version) {
		add(DoctorFinding{
			ID:       "mpv-outdated",
			RuleCode: "mpv-outdated",
			Severity: "warning",
			Title:    fmt.Sprintf("检测到过旧的 mpv 版本（%s），低于最低要求 0.37", caps.Version),
			TitleEN:  fmt.Sprintf("Outdated mpv %s detected (requires mpv >= 0.37)", caps.Version),
			Detail:   fmt.Sprintf("当前 mpv %s 低于官方最低支持版本 0.37（Ubuntu 24.04 LTS 基线），部分现代配置项、内置插件与实时快捷键同步可能不可用。建议升级至 mpv >= 0.37；Linux 发行版仓库版本较旧时可安装 Flatpak 版：flatpak install flathub io.mpv.Mpv", caps.Version),
			DetailEN: fmt.Sprintf("Detected mpv %s is below the minimum supported floor mpv >= 0.37 (Ubuntu 24.04 LTS baseline), so modern options, plugins, and live shortcut sync may not work reliably. Upgrade to mpv >= 0.37; on Linux distros with older packages, install Flatpak: flatpak install flathub io.mpv.Mpv", caps.Version),
		})
	}
	if env.IINADetected && env.IINAWarning != "" {
		detailEN := env.IINAWarningEN
		if detailEN == "" {
			detailEN = "IINA uses its own sandboxed mpv config directory and libmpv runtime; mpvhub manages upstream mpv (~/.config/mpv)."
		}
		add(DoctorFinding{
			ID:       "macos-iina-hint",
			RuleCode: "macos-iina-hint",
			Severity: "info",
			Title:    "检测到 macOS IINA",
			TitleEN:  "macOS IINA detected",
			Detail:   env.IINAWarning,
			DetailEN: detailEN,
		})
	}
	if env.MpvKind == "flatpak" {
		add(DoctorFinding{
			ID:       "linux-flatpak-mpv-hint",
			RuleCode: "linux-flatpak-mpv-hint",
			Severity: "info",
			Title:    "正在使用 Flatpak 版 mpv（io.mpv.Mpv）",
			TitleEN:  "Using Flatpak mpv (io.mpv.Mpv)",
			Detail:   "mpvhub 已自动通过 flatpak run 桥接自省与 Dry-run；若需要脚本/扩展访问宿主 mpvhub 或外部目录，可执行：flatpak override --user --filesystem=xdg-run/mh io.mpv.Mpv",
			DetailEN: "mpvhub automatically bridges introspection and Dry-run via flatpak run. If scripts/extensions need access to the host mpvhub runtime dir, run: flatpak override --user --filesystem=xdg-run/mh io.mpv.Mpv",
		})
	}
}

func buildEffectiveDoctorOptions(
	userEntries []ParsedEntry,
	managedState ManagedState,
) (eff, userLoc, managedEff map[string]string, userAfter map[string]ParsedEntry) {
	// Build effective top-level option map in true mpv top-to-bottom precedence:
	//   user(before anchor) -> managed PluginPatches -> managed GlobalOptions -> user(after anchor)
	eff = make(map[string]string)
	userLoc = make(map[string]string)
	managedEff = make(map[string]string)
	userAfter = make(map[string]ParsedEntry)

	for _, e := range userEntries {
		if e.Profile != "" || e.InsideAnchor {
			continue
		}
		if e.AfterAnchor {
			userAfter[e.Key] = e
		} else {
			eff[e.Key] = e.Value
			userLoc[e.Key] = fmt.Sprintf("mpv.conf:L%d", e.Line)
		}
	}
	for _, pp := range managedState.PluginPatches {
		for k, v := range pp.Options {
			eff[k] = v
			managedEff[k] = v
		}
	}
	for k, v := range managedState.GlobalOptions {
		eff[k] = v
		managedEff[k] = v
	}
	for k, e := range userAfter {
		eff[k] = e.Value
		userLoc[k] = fmt.Sprintf("mpv.conf:L%d", e.Line)
	}
	return eff, userLoc, managedEff, userAfter
}

func checkPostAnchorOverrides(userAfter map[string]ParsedEntry, managedEff map[string]string, add func(DoctorFinding)) {
	if len(userAfter) == 0 || len(managedEff) == 0 {
		return
	}
	afterKeys := make([]string, 0, len(userAfter))
	for k := range userAfter {
		afterKeys = append(afterKeys, k)
	}
	sort.Strings(afterKeys)
	for _, k := range afterKeys {
		ue := userAfter[k]
		mv, ok := managedEff[k]
		if !ok || strings.TrimSpace(mv) == "" || strings.TrimSpace(ue.Value) == strings.TrimSpace(mv) {
			continue
		}
		add(DoctorFinding{
			ID:       fmt.Sprintf("user-after-anchor-override-%s", k),
			RuleCode: "user-after-anchor-override",
			Severity: "warning",
			Title:    fmt.Sprintf("mpv.conf 第 %d 行的 %s=%s 覆盖了托管配置", ue.Line, k, ue.Value),
			TitleEN:  fmt.Sprintf("%s=%s at mpv.conf:L%d overrides managed config", k, ue.Value, ue.Line),
			Detail:   fmt.Sprintf("该行位于 # <<< mpvhub-managed-end <<< 之后，mpv 按自上而下顺序加载配置，因此实际生效值为 %q，托管配置中的 %q 已被覆盖。若希望以 mpvhub 为准，请将该行移至托管区块上方或删除。", ue.Value, mv),
			DetailEN: fmt.Sprintf("This line sits after # <<< mpvhub-managed-end <<<. Because mpv evaluates options top-to-bottom, %q takes effect and overrides the managed value %q. Move this line above the managed block or remove it if you want mpvhub to take precedence.", ue.Value, mv),
			Source:   fmt.Sprintf("mpv.conf:L%d", ue.Line),
		})
	}
}

func shadowedByPostAnchor(userAfter map[string]ParsedEntry, opts map[string]string) (string, bool) {
	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if ue, ok := userAfter[k]; ok {
			if !strings.EqualFold(strings.TrimSpace(ue.Value), strings.TrimSpace(opts[k])) {
				return fmt.Sprintf("mpv.conf:L%d", ue.Line), true
			}
		}
	}
	return "", false
}

func attachSafeDoctorFix(f *DoctorFinding, userAfter map[string]ParsedEntry, summaryZH, summaryEN string, opts map[string]string) {
	if loc, shadowed := shadowedByPostAnchor(userAfter, opts); shadowed {
		f.FixShadowedBy = loc
		f.Detail += fmt.Sprintf("（注意：该项位于 %s 的托管区块下方，写入托管配置无法覆盖，请直接修改该行或移至托管区块上方。）", loc)
		f.DetailEN += fmt.Sprintf(" (Note: %s sits below the managed anchor, so writing managed config cannot override it — edit or move that line above the anchor.)", loc)
		return
	}
	f.FixSummary = summaryZH
	f.FixSummaryEN = summaryEN
	f.FixOptions = opts
}

func scanDoctorInstalledScripts(configDir string) ([]string, string) {
	scriptsDir := filepath.Join(configDir, "scripts")
	entries, err := os.ReadDir(scriptsDir)
	if err != nil {
		return nil, ""
	}
	var installed []string
	hasCustomOSC := ""
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		installed = append(installed, name)
		low := strings.ToLower(name)
		if strings.Contains(low, "uosc") || strings.Contains(low, "modernz") || strings.Contains(low, "modernx") || strings.Contains(low, "osc_modern") {
			hasCustomOSC = name
		}
	}
	sort.Strings(installed)
	return installed, hasCustomOSC
}

func checkDoctorOptionRules(
	eff, userLoc map[string]string,
	userAfter map[string]ParsedEntry,
	hasCustomOSC string,
	opts DoctorOptions,
	add func(DoctorFinding),
) {
	// Rule 1: Deprecated profile=gpu-hq
	if strings.EqualFold(eff["profile"], "gpu-hq") {
		f := DoctorFinding{
			ID:       "deprecated-gpu-hq",
			RuleCode: "deprecated-gpu-hq",
			Severity: "warning",
			Title:    "使用了已弃用的 profile=gpu-hq",
			TitleEN:  "Deprecated profile=gpu-hq detected",
			Detail:   "mpv 0.37+ 已将 gpu-hq 替换为 high-quality，继续使用旧名称将在后续版本报错或失去优化。",
			DetailEN: "mpv 0.37+ replaced gpu-hq with high-quality; keeping the old name may emit warnings or miss quality defaults.",
			Source:   userLoc["profile"],
		}
		attachSafeDoctorFix(&f, userAfter, "在托管配置中切换为 profile=high-quality", "Switch managed config to profile=high-quality", map[string]string{"profile": "high-quality"})
		add(f)
	}

	// Rule 2: Custom OSC installed without osc=no
	if hasCustomOSC != "" && !strings.EqualFold(eff["osc"], "no") {
		f := DoctorFinding{
			ID:       "dual-osc-conflict",
			RuleCode: "dual-osc-conflict",
			Severity: "warning",
			Title:    fmt.Sprintf("已安装第三方界面 %s，但未关闭内置 OSC", hasCustomOSC),
			TitleEN:  fmt.Sprintf("Custom UI %s installed while built-in OSC is still enabled", hasCustomOSC),
			Detail:   "同时开启原版 OSC 与第三方界面会导致底部控制栏重叠与点击冲突。",
			DetailEN: "Running both the built-in OSC and a custom UI causes overlapping seekbars and pointer conflicts.",
			Source:   userLoc["osc"],
		}
		attachSafeDoctorFix(&f, userAfter, "设置 osc=no 与 osd-bar=no", "Set osc=no and osd-bar=no", map[string]string{"osc": "no", "osd-bar": "no"})
		add(f)
	}

	// Rule 3: sub-ass-override=force/strip hurts ASS/Danmaku
	ov := strings.ToLower(strings.TrimSpace(eff["sub-ass-override"]))
	if ov == "force" || ov == "strip" {
		f := DoctorFinding{
			ID:       "sub-ass-override-destructive",
			RuleCode: "sub-ass-override-destructive",
			Severity: "warning",
			Title:    fmt.Sprintf("sub-ass-override=%s 会破坏特效字幕排版", ov),
			TitleEN:  fmt.Sprintf("sub-ass-override=%s breaks styled ASS subtitles", ov),
			Detail:   "该选项会剥离精排 ASS 字幕的定位、渐变与特效标签；如无特殊需求建议改为 yes 或 no。",
			DetailEN: "This setting strips positioning, colors, and animations from ASS subtitles and danmaku overlays; prefer yes or no.",
			Source:   userLoc["sub-ass-override"],
		}
		attachSafeDoctorFix(&f, userAfter, "改为 sub-ass-override=yes", "Set sub-ass-override=yes", map[string]string{"sub-ass-override": "yes"})
		add(f)
	}

	// Rule 4: vo=gpu-next + opengl-pbo / incompatible options
	if strings.EqualFold(eff["vo"], "gpu-next") && eff["opengl-pbo"] != "" {
		add(DoctorFinding{
			ID:       "gpu-next-opengl-pbo",
			RuleCode: "gpu-next-opengl-pbo",
			Severity: "info",
			Title:    "vo=gpu-next 下 opengl-pbo 无效",
			TitleEN:  "opengl-pbo has no effect under vo=gpu-next",
			Detail:   "opengl-pbo 仅作用于旧版 vo=gpu 的 OpenGL 后端，在 gpu-next（libplacebo）下不会生效。",
			DetailEN: "opengl-pbo only applies to the legacy OpenGL backend in vo=gpu and is ignored by vo=gpu-next (libplacebo).",
			Source:   userLoc["opengl-pbo"],
		})
	}

	// Rule 5: hwdec zero-copy + vf video filter hint
	hw := strings.ToLower(strings.TrimSpace(eff["hwdec"]))
	if eff["vf"] != "" && (hw == "auto" || hw == "auto-safe" || hw == "d3d11va" || hw == "nvdec" || hw == "vaapi") {
		f := DoctorFinding{
			ID:       "hwdec-vf-copy-needed",
			RuleCode: "hwdec-vf-copy-needed",
			Severity: "warning",
			Title:    "存在视频滤镜（vf=）但硬解未启用 copy 模式",
			TitleEN:  "Video filters (vf=) active with zero-copy hardware decoding",
			Detail:   "零拷贝硬解模式下许多 CPU 视频滤镜会自动失效或触发回退，建议改用 hwdec=auto-copy。",
			DetailEN: "Many CPU video filters fail or silently fall back under zero-copy hwdec; switch to hwdec=auto-copy for filter compatibility.",
			Source:   userLoc["hwdec"],
		}
		attachSafeDoctorFix(&f, userAfter, "切换为 hwdec=auto-copy", "Switch to hwdec=auto-copy", map[string]string{"hwdec": "auto-copy"})
		add(f)
	}

	// Rule 6: Hardware decoding not enabled
	if hw == "" || hw == "no" {
		f := DoctorFinding{
			ID:       "hwdec-disabled",
			RuleCode: "hwdec-disabled",
			Severity: "info",
			Title:    "尚未显式启用硬件解码",
			TitleEN:  "Hardware video decoding is not enabled",
			Detail:   "播放 4K/HEVC/AV1 视频时开启 hwdec=auto-safe 可显著降低 CPU 占用与发热。",
			DetailEN: "Enabling hwdec=auto-safe significantly reduces CPU load, heat, and battery drain during 4K/HEVC/AV1 playback.",
			Source:   userLoc["hwdec"],
		}
		attachSafeDoctorFix(&f, userAfter, "开启 hwdec=auto-safe", "Enable hwdec=auto-safe", map[string]string{"hwdec": "auto-safe"})
		add(f)
	}

	// Rule 7: Windows missing CJK sub-font (strictly gated to zh* locales so English Windows users are never forced onto CJK font)
	if runtime.GOOS == "windows" && isZhLocale(opts.Locale) && strings.TrimSpace(eff["sub-font"]) == "" {
		f := DoctorFinding{
			ID:       "windows-cjk-sub-font",
			RuleCode: "windows-cjk-sub-font",
			Severity: "info",
			Title:    "Windows 未指定中文字幕字体",
			TitleEN:  "No explicit subtitle font set on Windows",
			Detail:   "纯文本 SRT 字幕在 Windows 上可能回落至 SimSun/Arial，建议指定 Microsoft YaHei UI。",
			DetailEN: "Plain-text SRT subtitles may fall back to legacy fonts on Windows; setting Microsoft YaHei UI improves clarity.",
			Source:   userLoc["sub-font"],
		}
		attachSafeDoctorFix(&f, userAfter, "设置 sub-font=\"Microsoft YaHei UI\"", "Set sub-font=\"Microsoft YaHei UI\"", map[string]string{"sub-font": "Microsoft YaHei UI"})
		add(f)
	}

	// Rule 8: Missing keep-open usability tip
	if eff["keep-open"] == "" {
		f := DoctorFinding{
			ID:       "tip-keep-open",
			RuleCode: "tip-keep-open",
			Severity: "info",
			Title:    "建议开启播完不自动关闭（keep-open=yes）",
			TitleEN:  "Keep window open when playback finishes (keep-open=yes)",
			Detail:   "原版 mpv 播放至最后一帧会立即退出窗口，设为 yes 可停留在末帧方便回看或切集。",
			DetailEN: "Upstream mpv exits immediately at end-of-file. Setting keep-open=yes pauses on the final frame so you can seek back or switch episodes.",
			Source:   userLoc["keep-open"],
		}
		attachSafeDoctorFix(&f, userAfter, "设置 keep-open=yes", "Set keep-open=yes", map[string]string{"keep-open": "yes"})
		add(f)
	}
}

func checkDoctorSymlink(mpvConfPath string, add func(DoctorFinding)) {
	st, err := os.Lstat(mpvConfPath)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return
	}
	realTarget, rerr := filepath.EvalSymlinks(mpvConfPath)
	if rerr != nil || !strings.HasPrefix(realTarget, "/nix/store/") {
		return
	}
	add(DoctorFinding{
		ID:       "readonly-nix-symlink",
		RuleCode: "readonly-nix-symlink",
		Severity: "warning",
		Title:    "mpv.conf 指向只读的 /nix/store 符号链接",
		TitleEN:  "mpv.conf points to a read-only /nix/store symlink",
		Detail:   fmt.Sprintf("当前 mpv.conf -> %s 不可直接写入，请在 Home Manager 中手动添加 include=\"~~/.mpvhub/managed.mpv.conf\" 或转为可写副本。", realTarget),
		DetailEN: fmt.Sprintf("mpv.conf -> %s is read-only. Add include=\"~~/.mpvhub/managed.mpv.conf\" in Home Manager or switch to a writable file.", realTarget),
	})
}

func checkDoctorDryRun(
	ctx context.Context,
	env mpvenv.EnvInfo,
	userRaw, managedRaw []byte,
	add func(DoctorFinding),
) *mpvenv.DryRunResult {
	if !env.MpvFound || (len(userRaw) == 0 && len(managedRaw) == 0) {
		return nil
	}
	dr, err := mpvenv.DryRunConfig(ctx, env.MpvBin, env.ConfigDir, string(userRaw), string(managedRaw))
	if err != nil {
		return nil
	}
	for idx, iss := range dr.Issues {
		src := iss.File
		if iss.Line > 0 {
			src = fmt.Sprintf("%s:L%d", iss.File, iss.Line)
		}
		add(DoctorFinding{
			ID:       fmt.Sprintf("dryrun-%s-%d", iss.Severity, idx+1),
			RuleCode: "dryrun-issue",
			Severity: iss.Severity,
			Title:    "mpv 实机配置校验发现问题",
			TitleEN:  "Real mpv config validation reported an issue",
			Detail:   iss.Message,
			DetailEN: iss.Message,
			Source:   src,
		})
	}
	return &dr
}

func checkDoctorSystemDeps(configDir string, add func(DoctorFinding)) {
	rawLF, err := os.ReadFile(filepath.Join(configDir, ".mpvhub", "lockfile.json")) //nolint:gosec // G304: reads .mpvhub/lockfile.json inside mpv configDir
	if err != nil {
		return
	}
	var lf struct {
		Packages map[string]struct {
			ID         string   `json:"id"`
			Status     string   `json:"status"`
			SystemDeps []string `json:"systemDeps"`
		} `json:"packages"`
	}
	if json.Unmarshal(rawLF, &lf) != nil || len(lf.Packages) == 0 {
		return
	}
	pkgIDs := make([]string, 0, len(lf.Packages))
	for id := range lf.Packages {
		pkgIDs = append(pkgIDs, id)
	}
	sort.Strings(pkgIDs)
	for _, pid := range pkgIDs {
		lp := lf.Packages[pid]
		if lp.Status != "enabled" || len(lp.SystemDeps) == 0 {
			continue
		}
		for _, dep := range lp.SystemDeps {
			dep = strings.TrimSpace(dep)
			if dep == "" || mpvenv.CheckSystemDep(dep) {
				continue
			}
			add(DoctorFinding{
				ID:       fmt.Sprintf("missing-sysdep-%s-%s", strings.ReplaceAll(pid, "/", "_"), dep),
				RuleCode: "missing-sysdep",
				Severity: "warning",
				Title:    fmt.Sprintf("插件 %s 依赖的外部命令 %q 未在 PATH 中找到", pid, dep),
				TitleEN:  fmt.Sprintf("Missing system tool %q required by plugin %s", dep, pid),
				Detail:   fmt.Sprintf("已启用插件 %s 声明需要系统命令 %q，但当前环境 PATH 无法定位该程序；请先安装对应软件或在插件配置中手动指定路径。", pid, dep),
				DetailEN: fmt.Sprintf("Enabled plugin %s declares external tool %q, which was not found in PATH. Install it or configure its path in plugin options.", pid, dep),
				Source:   ".mpvhub/lockfile.json",
			})
		}
	}
}

// RedactDoctorReport returns a deep copy of rep with the user's home directory
// (both slash and backslash forms) replaced by "~" and OS username segments
// anonymized so the report can be safely shared in public bug reports.
func RedactDoctorReport(rep DoctorReport) DoctorReport {
	home, _ := os.UserHomeDir()
	return redactDoctorReportWithHome(rep, home)
}

func redactDoctorReportWithHome(rep DoctorReport, home string) DoctorReport {
	home = strings.TrimRight(strings.TrimSpace(home), `/\`)
	var patterns []*regexp.Regexp
	if home != "" {
		slash := strings.ReplaceAll(home, `\`, `/`)
		parts := strings.Split(slash, "/")
		segs := make([]string, len(parts))
		for i, p := range parts {
			segs[i] = regexp.QuoteMeta(p)
		}
		// Match exact home directory case-insensitively with either slash or backslash separators.
		if re, err := regexp.Compile(`(?i)` + strings.Join(segs, `[/\\]`)); err == nil {
			patterns = append(patterns, re)
		}
		// Fallback for OS username embedded in standard profile prefixes (/home/<user>, /Users/<user>,
		// [X:]\Users\<user>, \Users\<user>) even when drive letter or casing differs on Windows.
		base := path.Base(slash)
		if base != "" && base != "/" && base != "." && base != "root" {
			if re, err := regexp.Compile(`(?i)(?:[a-z]:)?(?:[/\\]users[/\\]|/home/)` + regexp.QuoteMeta(base)); err == nil {
				patterns = append(patterns, re)
			}
		}
	}
	clean := func(s string) string {
		if len(patterns) == 0 || s == "" {
			return s
		}
		for _, re := range patterns {
			s = re.ReplaceAllString(s, "~")
		}
		return s
	}

	out := rep
	out.ConfigDir = clean(rep.ConfigDir)
	if len(rep.Findings) > 0 {
		out.Findings = make([]DoctorFinding, len(rep.Findings))
		for i, f := range rep.Findings {
			f.Title = clean(f.Title)
			f.TitleEN = clean(f.TitleEN)
			f.Detail = clean(f.Detail)
			f.DetailEN = clean(f.DetailEN)
			f.Source = clean(f.Source)
			f.FixSummary = clean(f.FixSummary)
			f.FixSummaryEN = clean(f.FixSummaryEN)
			f.FixShadowedBy = clean(f.FixShadowedBy)
			if len(f.FixOptions) > 0 {
				cp := make(map[string]string, len(f.FixOptions))
				for k, v := range f.FixOptions {
					cp[k] = clean(v)
				}
				f.FixOptions = cp
			}
			out.Findings[i] = f
		}
	}
	if rep.DryRun != nil {
		dr := *rep.DryRun
		dr.RawLog = clean(dr.RawLog)
		if len(rep.DryRun.Issues) > 0 {
			dr.Issues = make([]mpvenv.DryRunIssue, len(rep.DryRun.Issues))
			for i, iss := range rep.DryRun.Issues {
				iss.File = clean(iss.File)
				iss.Message = clean(iss.Message)
				dr.Issues[i] = iss
			}
		}
		out.DryRun = &dr
	}
	return out
}
