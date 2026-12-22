package qrcode

import (
	"errors"
	"fmt"
	"strings"
)

// Pure Go standard-library QR Code generator (Byte mode, ECC Level L, Versions 1..10).
// Supports payloads up to 271 UTF-8 bytes and renders compact inline SVG (<svg><path/></svg>).

type versionSpec struct {
	version    int
	size       int
	totalCode  int
	eccPerBlk  int
	numBlocks  int
	alignPos   []int
}

var versionsL = []versionSpec{
	{1, 21, 26, 7, 1, nil},
	{2, 25, 44, 10, 1, []int{6, 18}},
	{3, 29, 70, 15, 1, []int{6, 22}},
	{4, 33, 100, 20, 1, []int{6, 26}},
	{5, 37, 134, 26, 1, []int{6, 30}},
	{6, 41, 172, 18, 2, []int{6, 34}},
	{7, 45, 196, 20, 2, []int{6, 22, 38}},
	{8, 49, 242, 24, 2, []int{6, 24, 42}},
	{9, 53, 292, 30, 2, []int{6, 26, 46}},
	{10, 57, 346, 18, 4, []int{6, 28, 50}},
}

var gfExp [512]byte
var gfLog [256]byte

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

func rsGeneratorPoly(degree int) []byte {
	poly := []byte{1}
	for i := 0; i < degree; i++ {
		next := make([]byte, len(poly)+1)
		root := gfExp[i]
		for j, coef := range poly {
			next[j] ^= coef
			next[j+1] ^= gfMul(coef, root)
		}
		poly = next
	}
	return poly
}

func rsRemainder(data []byte, degree int) []byte {
	gen := rsGeneratorPoly(degree)
	rem := make([]byte, degree)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[degree-1] = 0
		if factor != 0 {
			for i := 0; i < degree; i++ {
				rem[i] ^= gfMul(gen[i+1], factor)
			}
		}
	}
	return rem
}

// Matrix represents a square QR symbol (true = dark module).
type Matrix struct {
	Size int
	Bits []bool
}

func (m *Matrix) At(x, y int) bool {
	return m.Bits[y*m.Size+x]
}

// Encode encodes text as a QR Code matrix (Byte mode, ECC Level L).
func Encode(text string) (*Matrix, error) {
	raw := []byte(text)
	if len(raw) == 0 {
		return nil, errors.New("qrcode: empty payload")
	}
	var spec *versionSpec
	for i := range versionsL {
		v := &versionsL[i]
		dataCodewords := v.totalCode - v.eccPerBlk*v.numBlocks
		charCountBits := 8
		if v.version >= 10 {
			charCountBits = 16
		}
		neededBits := 4 + charCountBits + len(raw)*8
		if neededBits <= dataCodewords*8 {
			spec = v
			break
		}
	}
	if spec == nil {
		return nil, fmt.Errorf("qrcode: payload too long (%d bytes, max 271)", len(raw))
	}

	dataCodewords := spec.totalCode - spec.eccPerBlk*spec.numBlocks
	codewords := buildDataCodewords(raw, spec.version, dataCodewords)
	finalBytes := interleaveBlocks(codewords, spec)

	size := spec.size
	modules := make([]bool, size*size)
	isFunc := make([]bool, size*size)

	drawFunctionPatterns(size, spec, modules, isFunc)
	placeDataBits(size, modules, isFunc, finalBytes)

	bestMask := 0
	bestPenalty := int(^uint(0) >> 1)
	var bestModules []bool
	for mask := 0; mask < 8; mask++ {
		cand := append([]bool(nil), modules...)
		applyMask(size, cand, isFunc, mask)
		drawFormatBits(size, cand, mask)
		if spec.version >= 7 {
			drawVersionBits(size, cand, spec.version)
		}
		p := penaltyScore(size, cand)
		if p < bestPenalty {
			bestPenalty = p
			bestMask = mask
			bestModules = cand
		}
	}
	_ = bestMask
	return &Matrix{Size: size, Bits: bestModules}, nil
}

// RenderSVG generates a clean, self-contained inline SVG string for text.
func RenderSVG(text string, quietZone int) (string, error) {
	if quietZone < 0 {
		quietZone = 4
	}
	m, err := Encode(text)
	if err != nil {
		return "", err
	}
	dim := m.Size + quietZone*2
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges" role="img" aria-label="QR Code">`, dim, dim)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#ffffff"/>`, dim, dim)
	b.WriteString(`<path fill="#111111" d="`)
	for y := 0; y < m.Size; y++ {
		x := 0
		for x < m.Size {
			if !m.At(x, y) {
				x++
				continue
			}
			start := x
			for x < m.Size && m.At(x, y) {
				x++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", start+quietZone, y+quietZone, x-start, x-start)
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

func buildDataCodewords(raw []byte, version, dataCodewords int) []byte {
	var bits []byte
	pushBits := func(val, count int) {
		for i := count - 1; i >= 0; i-- {
			bits = append(bits, byte((val>>uint(i))&1))
		}
	}
	// Mode indicator: Byte = 0100
	pushBits(0x4, 4)
	if version >= 10 {
		pushBits(len(raw), 16)
	} else {
		pushBits(len(raw), 8)
	}
	for _, b := range raw {
		pushBits(int(b), 8)
	}
	capBits := dataCodewords * 8
	for i := 0; i < 4 && len(bits) < capBits; i++ {
		bits = append(bits, 0)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}
	out := make([]byte, 0, dataCodewords)
	for i := 0; i < len(bits); i += 8 {
		var v byte
		for j := 0; j < 8; j++ {
			v = (v << 1) | bits[i+j]
		}
		out = append(out, v)
	}
	pad := [2]byte{0xEC, 0x11}
	for i := 0; len(out) < dataCodewords; i++ {
		out = append(out, pad[i&1])
	}
	return out
}

func interleaveBlocks(data []byte, spec *versionSpec) []byte {
	nb := spec.numBlocks
	shortLen := len(data) / nb
	longBlocks := len(data) % nb
	shortBlocks := nb - longBlocks

	dataBlocks := make([][]byte, nb)
	eccBlocks := make([][]byte, nb)
	pos := 0
	for i := 0; i < nb; i++ {
		blen := shortLen
		if i >= shortBlocks {
			blen++
		}
		blk := data[pos : pos+blen]
		pos += blen
		dataBlocks[i] = blk
		eccBlocks[i] = rsRemainder(blk, spec.eccPerBlk)
	}

	out := make([]byte, 0, spec.totalCode)
	maxDataLen := shortLen
	if longBlocks > 0 {
		maxDataLen++
	}
	for col := 0; col < maxDataLen; col++ {
		for b := 0; b < nb; b++ {
			if col < len(dataBlocks[b]) {
				out = append(out, dataBlocks[b][col])
			}
		}
	}
	for col := 0; col < spec.eccPerBlk; col++ {
		for b := 0; b < nb; b++ {
			out = append(out, eccBlocks[b][col])
		}
	}
	return out
}

func setFunc(size int, modules, isFunc []bool, x, y int, dark bool) {
	if x < 0 || y < 0 || x >= size || y >= size {
		return
	}
	idx := y*size + x
	modules[idx] = dark
	isFunc[idx] = true
}

func drawFinder(size int, modules, isFunc []bool, cx, cy int) {
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			x, y := cx+dx, cy+dy
			if x < 0 || y < 0 || x >= size || y >= size {
				continue
			}
			dist := dx
			if dist < 0 {
				dist = -dist
			}
			ay := dy
			if ay < 0 {
				ay = -ay
			}
			if ay > dist {
				dist = ay
			}
			dark := dist != 2 && dist != 4
			setFunc(size, modules, isFunc, x, y, dark)
		}
	}
}

func drawAlign(size int, modules, isFunc []bool, cx, cy int) {
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			adx, ady := dx, dy
			if adx < 0 {
				adx = -adx
			}
			if ady < 0 {
				ady = -ady
			}
			dist := adx
			if ady > dist {
				dist = ady
			}
			setFunc(size, modules, isFunc, cx+dx, cy+dy, dist != 1)
		}
	}
}

func drawFunctionPatterns(size int, spec *versionSpec, modules, isFunc []bool) {
	// Timing patterns
	for i := 0; i < size; i++ {
		setFunc(size, modules, isFunc, 6, i, i%2 == 0)
		setFunc(size, modules, isFunc, i, 6, i%2 == 0)
	}
	// Finder patterns
	drawFinder(size, modules, isFunc, 3, 3)
	drawFinder(size, modules, isFunc, size-4, 3)
	drawFinder(size, modules, isFunc, 3, size-4)
	// Alignment patterns
	n := len(spec.alignPos)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if (i == 0 && j == 0) || (i == 0 && j == n-1) || (i == n-1 && j == 0) {
				continue
			}
			drawAlign(size, modules, isFunc, spec.alignPos[i], spec.alignPos[j])
		}
	}
	// Reserve format info + dark module
	for i := 0; i <= 8; i++ {
		if i != 6 {
			setFunc(size, modules, isFunc, 8, i, false)
			setFunc(size, modules, isFunc, i, 8, false)
		}
	}
	for i := 0; i < 8; i++ {
		setFunc(size, modules, isFunc, size-1-i, 8, false)
		if i < 7 {
			setFunc(size, modules, isFunc, 8, size-1-i, false)
		}
	}
	setFunc(size, modules, isFunc, 8, size-8, true)
	// Reserve version info for version >= 7
	if spec.version >= 7 {
		for i := 0; i < 6; i++ {
			for j := 0; j < 3; j++ {
				setFunc(size, modules, isFunc, size-11+j, i, false)
				setFunc(size, modules, isFunc, i, size-11+j, false)
			}
		}
	}
}

func placeDataBits(size int, modules, isFunc []bool, data []byte) {
	bitIdx := 0
	totalBits := len(data) * 8
	upward := true
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < size; vert++ {
			y := vert
			if upward {
				y = size - 1 - vert
			}
			for dx := 0; dx < 2; dx++ {
				x := right - dx
				idx := y*size + x
				if isFunc[idx] {
					continue
				}
				var dark bool
				if bitIdx < totalBits {
					dark = ((data[bitIdx>>3] >> uint(7-(bitIdx&7))) & 1) != 0
					bitIdx++
				}
				modules[idx] = dark
			}
		}
		upward = !upward
	}
}

func applyMask(size int, modules, isFunc []bool, mask int) {
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			idx := y*size + x
			if isFunc[idx] {
				continue
			}
			var inv bool
			switch mask {
			case 0:
				inv = (x+y)%2 == 0
			case 1:
				inv = y%2 == 0
			case 2:
				inv = x%3 == 0
			case 3:
				inv = (x+y)%3 == 0
			case 4:
				inv = (y/2+x/3)%2 == 0
			case 5:
				inv = (x*y)%2+(x*y)%3 == 0
			case 6:
				inv = ((x*y)%2+(x*y)%3)%2 == 0
			case 7:
				inv = ((x+y)%2+(x*y)%3)%2 == 0
			}
			if inv {
				modules[idx] = !modules[idx]
			}
		}
	}
}

func drawFormatBits(size int, modules []bool, mask int) {
	// ECC Level L = 01 (format bits 01 << 3 | mask)
	data := (1 << 3) | mask
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	bits := ((data << 10) | rem) ^ 0x5412

	bitAt := func(i int) bool { return ((bits >> uint(i)) & 1) != 0 }
	for i := 0; i <= 5; i++ {
		modules[i*size+8] = bitAt(i)
	}
	modules[7*size+8] = bitAt(6)
	modules[8*size+8] = bitAt(7)
	modules[8*size+7] = bitAt(8)
	for i := 9; i < 15; i++ {
		modules[8*size+(14-i)] = bitAt(i)
	}
	for i := 0; i < 8; i++ {
		modules[8*size+(size-1-i)] = bitAt(i)
	}
	for i := 8; i < 15; i++ {
		modules[(size-15+i)*size+8] = bitAt(i)
	}
	modules[(size-8)*size+8] = true
}

func drawVersionBits(size int, modules []bool, version int) {
	rem := version
	for i := 0; i < 12; i++ {
		rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
	}
	bits := (version << 12) | rem
	for i := 0; i < 18; i++ {
		dark := ((bits >> uint(i)) & 1) != 0
		a := size - 11 + i%3
		b := i / 3
		modules[b*size+a] = dark
		modules[a*size+b] = dark
	}
}

func penaltyScore(size int, modules []bool) int {
	score := 0
	// Rule 1: 5+ consecutive same-color modules in rows/cols
	for y := 0; y < size; y++ {
		runLen, prev := 1, modules[y*size]
		for x := 1; x < size; x++ {
			cur := modules[y*size+x]
			if cur == prev {
				runLen++
				if runLen == 5 {
					score += 3
				} else if runLen > 5 {
					score++
				}
			} else {
				prev, runLen = cur, 1
			}
		}
	}
	for x := 0; x < size; x++ {
		runLen, prev := 1, modules[x]
		for y := 1; y < size; y++ {
			cur := modules[y*size+x]
			if cur == prev {
				runLen++
				if runLen == 5 {
					score += 3
				} else if runLen > 5 {
					score++
				}
			} else {
				prev, runLen = cur, 1
			}
		}
	}
	// Rule 2: 2x2 blocks
	for y := 0; y < size-1; y++ {
		for x := 0; x < size-1; x++ {
			c := modules[y*size+x]
			if c == modules[y*size+x+1] && c == modules[(y+1)*size+x] && c == modules[(y+1)*size+x+1] {
				score += 3
			}
		}
	}
	// Rule 4: dark ratio balance
	darkCount := 0
	for _, b := range modules {
		if b {
			darkCount++
		}
	}
	total := size * size
	k := (darkCount*20 - total*10)
	if k < 0 {
		k = -k
	}
	score += (k / total) * 10
	return score
}
