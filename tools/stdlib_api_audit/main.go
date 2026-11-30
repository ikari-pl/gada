// stdlib_api_audit: for each Go stdlib package GADA claims, list Go's exported
// funcs and methods and check whether an Ada subprogram with the name
// GADA's emitter would generate exists in the matching runtime spec.
//
// Usage: go run ./tools/stdlib_api_audit runtime/src [v]   (from the repo root;
// "v" lists present and missing symbols per package)
//
// Seed of the Phase 10 "Stdlib API gate" item (roadmap/10-stdlib-completion.md),
// committed as used in the 2026-11-30 audit. Known limits, to fix in that item:
//   - name-level only: a Go method is credited if *any* Ada subprogram in the
//     spec has its mapped name, so it over-counts (e.g. os.Root.Create is
//     credited by os.Create). Reachability from Go source is proven only by
//     tests/conformance, not by this tool.
//   - adaName copies compiler/internal/emit goNameToAdaMember instead of
//     sharing it; the package table copies compiler/internal/ir.StdlibPackages.
//   - counts funcs and methods only (not types, consts, vars).
package main

import (
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var pkgs = map[string]string{
	"errors": "Gada.Std.Errors", "strings": "Gada.Std.Strings", "strconv": "Gada.Std.Strconv",
	"bytes": "Gada.Std.Bytes", "io": "Gada.Std.IO", "bufio": "Gada.Std.Bufio", "os": "Gada.Std.OS",
	"sync": "Gada.Std.Sync", "time": "Gada.Std.Time", "runtime": "Gada.Std.Runtime",
	"net": "Gada.Std.Net", "encoding/json": "Gada.Std.Json", "net/http": "Gada.Std.Http",
	"hash/crc32": "Gada.Std.Hash.Crc32", "hash/crc64": "Gada.Std.Hash.Crc64", "hash/fnv": "Gada.Std.Hash.Fnv",
	"hash/adler32": "Gada.Std.Hash.Adler32", "crypto/sha256": "Gada.Std.Crypto.Sha256",
	"crypto/sha512": "Gada.Std.Crypto.Sha512", "crypto/sha1": "Gada.Std.Crypto.Sha1",
	"crypto/md5": "Gada.Std.Crypto.Md5", "crypto/hmac": "Gada.Std.Crypto.Hmac",
	"crypto/aes": "Gada.Std.Crypto.Aes", "crypto/cipher": "Gada.Std.Crypto.Cipher",
	"encoding/base64": "Gada.Std.Encoding.Base64", "encoding/hex": "Gada.Std.Encoding.Hex",
	"encoding/binary": "Gada.Std.Encoding.Binary", "encoding/csv": "Gada.Std.Encoding.Csv",
	"encoding/xml": "Gada.Std.Encoding.Xml", "fmt": "Gada.Std.Fmt",
}

// copy of compiler/internal/emit goNameToAdaMember (minus reserved-word suffix)
func adaName(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		if i > 0 && unicode.IsUpper(c) {
			p := r[i-1]
			if unicode.IsLower(p) || (unicode.IsUpper(p) && i+1 < len(r) && unicode.IsLower(r[i+1])) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(c)
	}
	return strings.ToLower(b.String())
}

var subRe = regexp.MustCompile(`(?mi)^\s*(?:overriding\s+)?(?:function|procedure)\s+([A-Za-z][A-Za-z0-9_]*)`)
var entRe = regexp.MustCompile(`(?mi)^\s*entry\s+([A-Za-z][A-Za-z0-9_]*)`)

func main() {
	src := os.Args[1]
	imp := importer.ForCompiler(token.NewFileSet(), "source", nil)
	paths := make([]string, 0, len(pkgs))
	for p := range pkgs {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	verbose := len(os.Args) > 2
	fmt.Printf("%-16s %9s %9s %9s\n", "package", "funcs", "methods", "total%")
	for _, p := range paths {
		file := filepath.Join(src, strings.ToLower(strings.ReplaceAll(pkgs[p], ".", "-"))+".ads")
		data, err := os.ReadFile(file)
		if err != nil {
			fmt.Printf("%-16s NO SPEC (%s)\n", p, filepath.Base(file))
			continue
		}
		have := map[string]bool{}
		for _, m := range subRe.FindAllStringSubmatch(string(data), -1) {
			n := strings.ToLower(m[1])
			have[n] = true
			have[strings.TrimSuffix(n, "_k")] = true
		}
		for _, m := range entRe.FindAllStringSubmatch(string(data), -1) {
			have[strings.ToLower(m[1])] = true
		}
		pk, err := imp.Import(p)
		if err != nil {
			fmt.Printf("%-16s import error %v\n", p, err)
			continue
		}
		var fHave, fAll, mHave, mAll int
		var missF, missM, gotF, gotM []string
		sc := pk.Scope()
		for _, n := range sc.Names() {
			o := sc.Lookup(n)
			if !o.Exported() {
				continue
			}
			switch o := o.(type) {
			case *types.Func:
				fAll++
				if have[adaName(n)] {
					fHave++
					gotF = append(gotF, n)
				} else {
					missF = append(missF, n)
				}
			case *types.TypeName:
				named, ok := o.Type().(*types.Named)
				if !ok {
					continue
				}
				ms := types.NewMethodSet(types.NewPointer(named))
				if types.IsInterface(named) {
					ms = types.NewMethodSet(named)
				}
				for i := 0; i < ms.Len(); i++ {
					f := ms.At(i).Obj()
					if !f.Exported() {
						continue
					}
					// only methods declared on this type (skip promoted ones)
					if sel := ms.At(i); len(sel.Index()) > 1 {
						continue
					}
					mAll++
					q := n + "." + f.Name()
					if have[adaName(f.Name())] {
						mHave++
						gotM = append(gotM, q)
					} else {
						missM = append(missM, q)
					}
				}
			}
		}
		tot := 0.0
		if fAll+mAll > 0 {
			tot = 100 * float64(fHave+mHave) / float64(fAll+mAll)
		}
		fmt.Printf("%-16s %4d/%-4d %4d/%-4d %7.0f%%\n", p, fHave, fAll, mHave, mAll, tot)
		if verbose {
			fmt.Printf("    have funcs: %s\n    have methods: %s\n    missing funcs: %s\n    missing methods: %s\n",
				strings.Join(gotF, " "), strings.Join(gotM, " "), strings.Join(missF, " "), strings.Join(missM, " "))
		}
	}
}
