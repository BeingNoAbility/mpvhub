package mpvconf

import (
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

func TestRedactDoctorReport(t *testing.T) {
	rep := DoctorReport{
		ConfigDir: `/home/alice/.config/mpv`,
		Findings: []DoctorFinding{
			{
				ID:       "test-1",
				Severity: "warning",
				Title:    "Issue under /home/alice/.config/mpv/mpv.conf",
				Detail:   `Read C:\Users\alice\AppData\Roaming\mpv\mpv.conf and /home/alice/videos`,
				DetailEN: `Check /home/alice/.config/mpv/scripts/foo.lua`,
				Source:   `/home/alice/.config/mpv/mpv.conf:L12`,
			},
		},
		DryRun: &mpvenv.DryRunResult{
			Issues: []mpvenv.DryRunIssue{
				{
					File:    `/home/alice/.config/mpv/mpv.conf`,
					Message: `Error parsing /home/alice/.config/mpv/mpv.conf`,
				},
			},
		},
	}

	got := redactDoctorReportWithHome(rep, `/home/alice`)
	if got.ConfigDir != `~/.config/mpv` {
		t.Fatalf("expected redacted ConfigDir, got %q", got.ConfigDir)
	}
	if strings.Contains(got.Findings[0].Detail, "alice") || !strings.Contains(got.Findings[0].Detail, "~/videos") {
		t.Fatalf("expected username redacted in Detail, got %q", got.Findings[0].Detail)
	}
	if strings.Contains(got.Findings[0].Source, "alice") {
		t.Fatalf("expected username redacted in Source, got %q", got.Findings[0].Source)
	}
	if strings.Contains(got.DryRun.Issues[0].Message, "alice") || !strings.HasPrefix(got.DryRun.Issues[0].File, "~") {
		t.Fatalf("expected DryRun issue redacted, got %+v", got.DryRun.Issues[0])
	}
	// Original report must remain unmodified (deep copy).
	if rep.ConfigDir != `/home/alice/.config/mpv` {
		t.Fatalf("original report mutated: %q", rep.ConfigDir)
	}

	// Windows-style home path redaction
	winRep := DoctorReport{
		ConfigDir: `C:\Users\bob\AppData\Roaming\mpv`,
		Findings: []DoctorFinding{
			{Detail: `Failed reading C:/Users/bob/AppData/Roaming/mpv/mpv.conf`},
		},
	}
	gotWin := redactDoctorReportWithHome(winRep, `C:\Users\bob`)
	if strings.Contains(gotWin.ConfigDir, "bob") || strings.Contains(gotWin.Findings[0].Detail, "bob") {
		t.Fatalf("expected Windows home redacted, got %+v", gotWin)
	}
}
