package source

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// FuzzSplitCmdline covers the hand-written tokeniser that reads the kernel
// command line -- the one place an operator's boot loader string becomes
// this process's input. The properties are structural, which is where a
// tokeniser fails: never more parameters than the line has runes, every
// parameter a substring of the line, and the value parseCmdline extracts a
// substring too, so no parameter can be invented out of quote handling.
func FuzzSplitCmdline(f *testing.F) {
	f.Add("")
	f.Add("corium.config=/run/config.yaml")
	f.Add(`corium.config="/run/with space.yaml"`)
	f.Add("root=LABEL=root corium.config=https://boot.example.com/n.yaml quiet")
	f.Add(`corium.config="unterminated`)
	f.Add(`"" "a"`)
	f.Add("\tcorium.config=x\n\r")

	f.Fuzz(func(t *testing.T, cmdline string) {
		fields := splitCmdline(cmdline)

		// Every parameter carries at least one rune, so the count is bounded
		// by the runes in the line.
		if len(fields) > utf8.RuneCountInString(cmdline) {
			t.Errorf("splitCmdline(%q) produced %d fields from %d runes",
				cmdline, len(fields), utf8.RuneCountInString(cmdline))
		}

		for _, field := range fields {
			if !strings.Contains(cmdline, field) {
				t.Errorf("splitCmdline(%q) invented a parameter %q", cmdline, field)
			}
		}

		value := parseCmdline(cmdline)

		// The value is the raw parameter trimmed of its quotes, and trimming
		// ends never invents a middle: what comes out is in what went in.
		if value != "" && !strings.Contains(cmdline, value) {
			t.Errorf("parseCmdline(%q) extracted %q, which is not in the line", cmdline, value)
		}
	})
}
