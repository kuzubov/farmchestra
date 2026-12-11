package projects

import (
	"strings"
	"unicode"
)

// translit spells Cyrillic letters (Russian, Ukrainian) in Latin, so folder
// names stay ASCII. Keys are lower-case code points.
var translit = map[rune]string{
	0x0430: "a",    // a
	0x0431: "b",    // b
	0x0432: "v",    // v
	0x0433: "g",    // g
	0x0434: "d",    // d
	0x0435: "e",    // e
	0x0451: "e",    // e
	0x0436: "zh",   // zh
	0x0437: "z",    // z
	0x0438: "i",    // i
	0x0439: "y",    // y
	0x043A: "k",    // k
	0x043B: "l",    // l
	0x043C: "m",    // m
	0x043D: "n",    // n
	0x043E: "o",    // o
	0x043F: "p",    // p
	0x0440: "r",    // r
	0x0441: "s",    // s
	0x0442: "t",    // t
	0x0443: "u",    // u
	0x0444: "f",    // f
	0x0445: "kh",   // kh
	0x0446: "ts",   // ts
	0x0447: "ch",   // ch
	0x0448: "sh",   // sh
	0x0449: "shch", // shch
	0x044A: "",     // hard/soft sign
	0x044B: "y",    // y
	0x044C: "",     // hard/soft sign
	0x044D: "e",    // e
	0x044E: "yu",   // yu
	0x044F: "ya",   // ya
	0x0456: "i",    // i
	0x0457: "yi",   // yi
	0x0454: "ye",   // ye
	0x0491: "g",    // g
}

// Slug turns a project name into an ASCII folder name: Latin letters, digits
// and underscores, at most 48 characters.
func Slug(name string) string {
	var b strings.Builder
	under := false
	put := func(s string) {
		for _, r := range s {
			if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
				b.WriteRune(unicode.ToLower(r))
				under = false
			} else if !under && b.Len() > 0 {
				b.WriteByte('_')
				under = true
			}
		}
	}
	for _, r := range name {
		if t, ok := translit[unicode.ToLower(r)]; ok {
			if t == "" {
				continue
			}
			put(t)
			continue
		}
		put(string(r))
	}
	s := strings.Trim(b.String(), "_")
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "_")
	}
	return s
}
