// SPDX-FileCopyrightText: 2026 Great Honor <randyinthedev@gmail.com>
// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: Apache-2.0

// brandgen — pqcaton 브랜드 그림의 원본. 그림 파일은 손으로 고치지 않고 여기를 고쳐 다시 만든다.
//
// 도형은 pqcota의 마크(docs/images, d281aa60, v0.20.0)에서 가져왔다. 초록 연결망(관측)과 고리 노드, 빨간 꼬리는 그대로이고,
// pqcota에서 흐린 겹이던 자리에 남색 연결망(선언)을 세웠다. 남색은 선언, 초록은 관측, 빨강은 선언에 없는 것이다.
//
// 글자는 Noto Sans Bold의 윤곽선이다(wordmark.glyphs). 글꼴 파일 없이 그리려고 쓰는 일곱 자의 윤곽선만 옮겨 두었다.
//
// 만드는 파일:
//
//	docs/images/logo.svg         마크와 글자
//	docs/images/mark.svg         마크(큰 자리)
//	docs/images/favicon.svg      마크(작은 자리, 선이 굵고 선언 쪽 노드가 없다)
//	docs/images/mark-header.svg  작은 마크의 밝은 바탕 전용(어두운 모드 색이 없다)
//	pkg/inventory/ui/static/favicon.svg  화면의 파비콘과 상단 마크(docs/images/favicon.svg와 같다)
//	docs/images/social-preview.svg  소셜 미리보기의 원본(1280 × 640, 로고와 한 문장)
//	docs/images/avatar.svg       아바타의 원본(512 × 512, 흰 바탕의 마크)
//
// social-preview.png와 avatar.png는 위 두 SVG를 같은 크기로 그린 것이다. 생성기가 만들지 않으므로 두 SVG가 바뀌면 다시 그려
// 함께 커밋한다(Chrome: --headless --screenshot --window-size=1280,640 또는 512,512). 한 문장의 글꼴은 그리는 기계의 것이다.
//
// usage: go run ./tools/brandgen [-root .] [-check]
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// name — 그림에 적는 이름. q만 빨갛다.
const name = "PqCATON"

// tagline — 소셜 미리보기에 적는 한 문장. README 머리의 영어 문장과 같다.
const tagline = "Compare what was declared. Decide what changes. Approve the plan."

// 색. 초록 · 빨강 · 글자색은 pqcota와 같고, 남색(선언)이 pqcaton의 색이다.
const light = `  .d{stroke:#183a68;fill:none;stroke-linejoin:round}
  .dn{fill:#e6eef8;stroke:#183a68}
  .o{stroke:#0F6E56;fill:none;stroke-linecap:round;stroke-linejoin:round}
  .on{fill:#0F6E56}
  .ring{fill:#E1F5EE;stroke:#0F6E56}
  .a{stroke:#c0453e;fill:none;stroke-linecap:round}
  .an{fill:#c0453e}
  .wm{fill:#1a2233}.q{fill:#c0453e}`

const dark = `  @media (prefers-color-scheme:dark){
    .d{stroke:#8fb4ea}.dn{fill:#12305a;stroke:#8fb4ea}
    .o{stroke:#5DCAA5}.on{fill:#5DCAA5}
    .ring{fill:#085041;stroke:#5DCAA5}
    .a{stroke:#e0736b}.an{fill:#e0736b}
    .wm{fill:#e6ebf2}.q{fill:#e0736b}
  }`

// mark — 큰 마크(120 × 120).
const mark = `<polyline class="d" points="27,46 69,36 81,74 37,86 27,46" stroke-width="5"/>
<circle class="dn" cx="27" cy="46" r="6" stroke-width="3"/>
<circle class="dn" cx="69" cy="36" r="6" stroke-width="3"/>
<circle class="dn" cx="37" cy="86" r="6" stroke-width="3"/>
<circle class="dn" cx="81" cy="74" r="6" stroke-width="3"/>
<polyline class="o" points="38,30 80,20 92,58 48,70 38,30" stroke-width="5"/>
<circle class="on" cx="38" cy="30" r="6.5"/>
<circle class="on" cx="80" cy="20" r="6.5"/>
<circle class="on" cx="48" cy="70" r="6.5"/>
<path class="a" d="M97 64 C109 72 109 90 101 100" stroke-width="4"/>
<circle class="an" cx="101" cy="100" r="6"/>
<circle class="ring" cx="92" cy="58" r="8" stroke-width="3"/>`

// small — 작은 마크(128 × 128). 16px에서도 읽히게 선을 굵게 하고 선언 쪽 노드를 뺐다.
const small = `<polyline class="d" points="18,44 68,32 82,76 30,92 18,44" stroke-width="8"/>
<polyline class="o" points="32,24 82,12 96,56 44,72 32,24" stroke-width="9"/>
<circle class="on" cx="32" cy="24" r="9"/>
<circle class="on" cx="82" cy="12" r="9"/>
<circle class="on" cx="44" cy="72" r="9"/>
<path class="a" d="M102 64 C114 74 112 94 102 104" stroke-width="7"/>
<circle class="an" cx="102" cy="104" r="8"/>
<circle class="ring" cx="96" cy="56" r="11" stroke-width="5"/>`

// 글자 자리: 마크 오른쪽 146에서 시작하고, 1000 단위의 윤곽선을 0.07배로 그린다(pqcota의 로고와 같은 크기다).
const (
	wordX     = 146
	wordY     = 84
	wordScale = 0.07
	wordPad   = 8
)

// kern — 글자 사이를 좁히는 양(1000 단위). 글꼴의 자간 표를 옮기지 않았으므로 눈에 띄는 쌍만 적는다.
var kern = map[string]int{"AT": -45, "TO": -18}

type glyph struct {
	advance int
	outline string
}

func readGlyphs(path string) (map[string]glyph, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]glyph{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) != 3 {
			return nil, fmt.Errorf("%s: want 3 tab-separated columns, got %d", path, len(cols))
		}
		adv, err := strconv.Atoi(cols[1])
		if err != nil {
			return nil, fmt.Errorf("%s: advance of %q: %w", path, cols[0], err)
		}
		out[cols[0]] = glyph{advance: adv, outline: cols[2]}
	}
	return out, sc.Err()
}

// wordmark 는 이름의 윤곽선과 전체 너비(1000 단위)를 낸다.
func wordmark(glyphs map[string]glyph) (string, int, error) {
	var b strings.Builder
	x := 0
	for i, r := range name {
		ch := string(r)
		g, ok := glyphs[ch]
		if !ok {
			return "", 0, fmt.Errorf("wordmark.glyphs has no outline for %q", ch)
		}
		class := "wm"
		if ch == "q" {
			class = "q"
		}
		fmt.Fprintf(&b, `<path class="%s" transform="translate(%d 0)" d="%s"/>`+"\n", class, x, g.outline)
		x += g.advance
		if i+1 < len(name) {
			x += kern[name[i:i+2]]
		}
	}
	return strings.TrimRight(b.String(), "\n"), x, nil
}

func svg(w, h int, body string, withDark bool) []byte {
	style := light
	if withDark {
		style += "\n" + dark
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-label="%s">`+"\n", w, h, w, h, name)
	b.WriteString("<!-- Generated by tools/brandgen. Do not edit: change the generator and run make generate. -->\n")
	fmt.Fprintf(&b, "<title>%s</title>\n<style>\n%s\n</style>\n%s\n</svg>\n", name, style, body)
	return b.Bytes()
}

// render 는 만들 파일을 리포 루트 기준 경로로 낸다.
func render(root string) (map[string][]byte, error) {
	glyphs, err := readGlyphs(filepath.Join(root, "tools", "brandgen", "wordmark.glyphs"))
	if err != nil {
		return nil, err
	}
	word, adv, err := wordmark(glyphs)
	if err != nil {
		return nil, err
	}
	logoW := wordX + int(float64(adv)*wordScale) + wordPad
	logo := fmt.Sprintf("<g>\n%s\n</g>\n<g transform=\"translate(%d %d) scale(%s)\">\n%s\n</g>",
		mark, wordX, wordY, strconv.FormatFloat(wordScale, 'f', -1, 64), word)
	fav := svg(128, 128, "<g>\n"+small+"\n</g>", true)
	// 소셜 미리보기: 로고를 1.75배로 가운데에, 그 아래 한 문장. 아바타: 마크를 3.6배로.
	const socialScale = 1.75
	social := fmt.Sprintf("<rect width=\"1280\" height=\"640\" fill=\"#f5f7fb\"/>\n<g transform=\"translate(%d 185) scale(%s)\">\n%s\n</g>\n"+
		"<text x=\"640\" y=\"492\" text-anchor=\"middle\" font-family=\"Helvetica Neue, Helvetica, Arial, sans-serif\" font-size=\"36\" fill=\"#5b6478\">%s</text>",
		(1280-int(float64(logoW)*socialScale))/2, strconv.FormatFloat(socialScale, 'f', -1, 64), logo, tagline)
	avatar := "<rect width=\"512\" height=\"512\" fill=\"#ffffff\"/>\n<g transform=\"translate(40 44) scale(3.6)\">\n" + mark + "\n</g>"
	return map[string][]byte{
		"docs/images/logo.svg":                svg(logoW, 120, logo, true),
		"docs/images/mark.svg":                svg(120, 120, "<g>\n"+mark+"\n</g>", true),
		"docs/images/favicon.svg":             fav,
		"docs/images/mark-header.svg":         svg(128, 128, "<g>\n"+small+"\n</g>", false),
		"pkg/inventory/ui/static/favicon.svg": fav,
		"docs/images/social-preview.svg":      svg(1280, 640, social, false),
		"docs/images/avatar.svg":              svg(512, 512, avatar, false),
	}, nil
}

func main() {
	root := flag.String("root", ".", "repository root")
	check := flag.Bool("check", false, "fail if a committed image differs from what the generator makes")
	flag.Parse()
	files, err := render(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "brandgen:", err)
		os.Exit(1)
	}
	stale := 0
	for rel, want := range files {
		path := filepath.Join(*root, filepath.FromSlash(rel))
		if *check {
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, want) {
				fmt.Fprintf(os.Stderr, "brandgen: %s is not what the generator makes; run make generate and commit the result\n", rel)
				stale++
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "brandgen:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, want, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "brandgen:", err)
			os.Exit(1)
		}
	}
	if stale > 0 {
		os.Exit(1)
	}
}
