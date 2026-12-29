package dandan

import (
	"math"
	"strings"
	"testing"
)

func FuzzParseBiliXML(f *testing.F) {
	for _, seed := range []string{
		`<i><d p="12.5,1,25,16777215,1700000000,0,abc,1">hello &amp; world</d><d p="3.2,4,25,0">bottom</d><d p="5.0,5,25,16711680">top</d></i>`,
		`<d p="1.0,7,25,16777215">["advanced","scripted"]</d><d p="2.0,8,25,0">code()</d><d p="3.0,9,25,0">bas</d>`,
		`<d p="0.0,6,25,16777215"><![CDATA[cdata text]]></d>`,
		`<d p="NaN,1,25,0">nan-time</d><d p="1e309,1,25,0">inf-time</d>`,
		`<d p="1,1,25">too-few-fields</d><d p="1,1,25,0">   </d>`,
		`<d p="10.0,1,25,16777215">&lt;script&gt;&#x4e2d;&#25991;</d>`,
		`<d p="1.5,1,25,0">unclosed`,
		``,
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, xml string) {
		if len(xml) > 64*1024 {
			return
		}
		entries := ParseBiliXML(xml)
		hasNaN := false
		for _, e := range entries {
			if e.Mode != ModeScroll && e.Mode != ModeBottom && e.Mode != ModeTop {
				t.Fatalf("ParseBiliXML emitted unsupported mode %d", e.Mode)
			}
			if strings.TrimSpace(e.Text) == "" {
				t.Fatalf("ParseBiliXML emitted blank comment entry: %+v", e)
			}
			if e.Source != "BiliBili" {
				t.Fatalf("unexpected Source %q", e.Source)
			}
			if math.IsNaN(e.TimeSec) {
				hasNaN = true
			}
		}
		if !hasNaN {
			for i := 1; i < len(entries); i++ {
				if entries[i-1].TimeSec > entries[i].TimeSec {
					t.Fatalf("entries not sorted by TimeSec: %v > %v", entries[i-1].TimeSec, entries[i].TimeSec)
				}
			}
		}
	})
}
