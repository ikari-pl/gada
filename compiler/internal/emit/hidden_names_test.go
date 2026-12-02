package emit

import (
	"regexp"
	"testing"
)

var (
	hiddenUseRE  = regexp.MustCompile(`\bGada_[A-Za-z0-9_]+`)
	hiddenDeclRE = regexp.MustCompile(`(?m)(?:^|[(;])\s*(Gada_[A-Za-z0-9_]+)\s*:|\bfor\s+(Gada_[A-Za-z0-9_]+)\s+in\b|\b(?:procedure|function|type|subtype)\s+(Gada_[A-Za-z0-9_]+)|<<(Gada_[A-Za-z0-9_]+)>>`)
)

// undeclaredHiddenNames returns every emitter-invented Gada_<Kind>_<N>
// name that src references but never declares. A hidden name renamed at
// its declaration but not at one of its uses (the select-receive
// regression of review round 2: Gada_V_1_1 declared, V_1_1 read) would
// otherwise only show up as a GNAT error in an integration build.
func undeclaredHiddenNames(src string) []string {
	declared := map[string]bool{}
	for _, m := range hiddenDeclRE.FindAllStringSubmatch(src, -1) {
		for _, g := range m[1:] {
			declared[g] = true
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, u := range hiddenUseRE.FindAllString(src, -1) {
		if !declared[u] && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

// oldHiddenRE matches the pre-Gada_ spellings of hidden names; none may
// appear in emitted code once every hidden name carries the prefix.
var oldHiddenRE = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.])((?:V|OK|Sel_Cases|Sel_Idx|Discard|Discard_OK|Defer|Defer_Closure|Go_Closure|Go_Worker|Allocate_Closure|Closure_Addr|Index|Range|Cursor|Count|Str|Offset|Rune|Width|Chan|Value|Loop|Continue|Anon|Arg)_[0-9]+(?:_[0-9]+)?)\b`)

func checkHiddenNames(t *testing.T, name, src string) {
	t.Helper()
	if u := undeclaredHiddenNames(src); len(u) > 0 {
		t.Errorf("%s: hidden names used but never declared: %v", name, u)
	}
	if m := oldHiddenRE.FindStringSubmatch(src); m != nil {
		t.Errorf("%s: hidden name %q is missing the Gada_ prefix", name, m[1])
	}
}

func TestUndeclaredHiddenNames(t *testing.T) {
	t.Parallel()
	src := "declare\n   Gada_V_1_1 : constant P.Element_Ptr := new Integer'(0);\nbegin\n   X := Gada_V_1_1.all + Gada_V_1_2.all;\nend;\n"
	got := undeclaredHiddenNames(src)
	if len(got) != 1 || got[0] != "Gada_V_1_2" {
		t.Fatalf("undeclaredHiddenNames = %v, want [Gada_V_1_2]", got)
	}
	if m := oldHiddenRE.FindStringSubmatch("V : Gada.Core.Ints.Int := V_1_1.all;"); m == nil || m[1] != "V_1_1" {
		t.Fatalf("oldHiddenRE missed V_1_1: %v", m)
	}
	if m := oldHiddenRE.FindStringSubmatch("V : Gada.Core.Ints.Int := Gada_V_1_1.all; X := Slices_Of_Int.Len (S);"); m != nil {
		t.Fatalf("oldHiddenRE false positive: %v", m)
	}
}
