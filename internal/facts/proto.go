package facts

import (
	"strings"
	"unicode"
)

var protoExtractor = &Extractor{
	ID: "proto", Version: 1,
	Match:   func(p string) bool { return ext(p) == ".proto" },
	Extract: extractProto,
}

// extractProto reads a .proto file with a small tokenizer: package, imports, services with their rpcs, and
// messages and enums (nested ones as Outer.Inner).
func extractProto(src []byte) Facts {
	f := Facts{Lang: "proto"}
	toks := protoTokens(string(src))
	// stack of open blocks: "message X", "enum X", "service X", or "" for anything else (options, oneofs…).
	type block struct{ kind, name string }
	var stack []block
	scope := func(kind string) string {
		var parts []string
		for _, b := range stack {
			if b.kind == kind {
				parts = append(parts, b.name)
			}
		}
		return strings.Join(parts, ".")
	}
	next := func(i int) string {
		if i < len(toks) {
			return toks[i]
		}
		return ""
	}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch {
		case t == "package" && len(stack) == 0:
			f.Package = strings.TrimSuffix(next(i+1), ";")
		case t == "import" && len(stack) == 0:
			j := i + 1
			if n := next(j); n == "public" || n == "weak" {
				j++
			}
			if s := next(j); strings.HasPrefix(s, `"`) {
				f.Imports = append(f.Imports, strings.Trim(s, `"`))
			}
		case (t == "message" || t == "enum" || t == "service") && next(i+2) == "{":
			name := next(i + 1)
			full := name
			if t != "service" {
				if outer := scope("message"); outer != "" {
					full = outer + "." + name
				}
			}
			f.sym("proto-"+t, full, "")
			stack = append(stack, block{t, name})
			i += 2
		case t == "rpc" && len(stack) > 0 && stack[len(stack)-1].kind == "service":
			// rpc Name ( [stream] Req ) returns ( [stream] Resp )
			name := next(i + 1)
			j := i + 2
			req, resp := "", ""
			readType := func() string {
				if next(j) != "(" {
					return ""
				}
				j++
				s := ""
				for j < len(toks) && toks[j] != ")" {
					if s != "" {
						s += " "
					}
					s += toks[j]
					j++
				}
				j++
				return s
			}
			req = readType()
			if next(j) == "returns" {
				j++
				resp = readType()
			}
			f.sym("proto-rpc", stack[len(stack)-1].name+"."+name, req+" -> "+resp)
			i = j - 1
		case t == "{":
			stack = append(stack, block{})
		case t == "}":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	f.normalize()
	return f
}

// protoTokens splits proto source into identifiers, quoted strings and single punctuation characters, dropping
// comments.
func protoTokens(s string) []string {
	var toks []string
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return toks
			}
			i += end + 4
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) {
				j = len(s) - 1
			}
			toks = append(toks, `"`+s[i+1:j]+`"`)
			i = j + 1
		case unicode.IsSpace(rune(c)):
			i++
		case isIdent(c):
			j := i
			for j < len(s) && (isIdent(s[j]) || s[j] == '.') {
				j++
			}
			toks = append(toks, s[i:j])
			i = j
		default:
			toks = append(toks, string(c))
			i++
		}
	}
	return toks
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
