package ir

import (
	"sort"
	"strings"
)

// StdlibPackages maps a Go standard-library import path to the Ada
// package that ports it (Phase 5, stdlib wave 1). "fmt" is deliberately
// absent: it keeps the Phase 1 Gada.Core.IO special case until
// Gada.Std.Fmt supersedes it. The map lives in ir (not emit) so both
// the translator (which needs to recognise stdlib-qualified calls in
// expression position) and the emitter (which maps imports to `with`
// clauses) share one source of truth.
var StdlibPackages = map[string]string{
	"errors":          "Gada.Std.Errors",
	"strings":         "Gada.Std.Strings",
	"strconv":         "Gada.Std.Strconv",
	"bytes":           "Gada.Std.Bytes",
	"io":              "Gada.Std.IO",
	"bufio":           "Gada.Std.Bufio",
	"os":              "Gada.Std.OS",
	"sync":            "Gada.Std.Sync",
	"time":            "Gada.Std.Time",
	"runtime":         "Gada.Std.Runtime",
	"net":             "Gada.Std.Net",
	"encoding/json":   "Gada.Std.Json",
	"net/http":        "Gada.Std.Http",
	"hash/crc32":      "Gada.Std.Hash.Crc32",
	"hash/crc64":      "Gada.Std.Hash.Crc64",
	"hash/fnv":        "Gada.Std.Hash.Fnv",
	"hash/adler32":    "Gada.Std.Hash.Adler32",
	"crypto/sha256":   "Gada.Std.Crypto.Sha256",
	"crypto/sha512":   "Gada.Std.Crypto.Sha512",
	"crypto/sha1":     "Gada.Std.Crypto.Sha1",
	"crypto/md5":      "Gada.Std.Crypto.Md5",
	"crypto/hmac":     "Gada.Std.Crypto.Hmac",
	"crypto/aes":      "Gada.Std.Crypto.Aes",
	"crypto/cipher":   "Gada.Std.Crypto.Cipher",
	"encoding/base64": "Gada.Std.Encoding.Base64",
	"encoding/hex":    "Gada.Std.Encoding.Hex",
	"encoding/binary": "Gada.Std.Encoding.Binary",
	"encoding/csv":    "Gada.Std.Encoding.Csv",
	"encoding/xml":    "Gada.Std.Encoding.Xml",
}

// StdlibWave1 is StdlibPackages' keys, sorted — used in the emitter's
// unknown-import error message.
var StdlibWave1 = func() []string {
	out := make([]string, 0, len(StdlibPackages))
	for k := range StdlibPackages {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}()

// ImportLocalName is the name an import binds in its file: the alias
// when one is given, otherwise the last path segment ("strings" for
// "strings", "utf8" for "unicode/utf8"). The translator and the
// emitter both resolve qualified names through it, so an aliased
// import (`import str "strings"; str.ToUpper(x)`) lowers identically
// on both sides.
func ImportLocalName(path, alias string) string {
	if alias != "" {
		return alias
	}
	return path[strings.LastIndex(path, "/")+1:]
}
