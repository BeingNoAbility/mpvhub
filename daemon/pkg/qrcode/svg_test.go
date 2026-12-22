package qrcode_test

import (
	"strings"
	"testing"

	"github.com/BeingNoAbility/uvu-mpv-plugin/daemon/pkg/qrcode"
)

func TestQRCodeRenderSVG(t *testing.T) {
	url := "http://192.168.1.65:49152/companion/#pair=0123456789abcdef0123456789abcdef"
	svg, err := qrcode.RenderSVG(url, 4)
	if err != nil {
		t.Fatalf("RenderSVG failed: %v", err)
	}
	if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") || !strings.Contains(svg, "<path ") {
		t.Fatalf("unexpected SVG output: %s", svg[:min(len(svg), 120)])
	}
	if strings.Contains(svg, "<script") {
		t.Fatal("SVG must never contain script tags")
	}
}
