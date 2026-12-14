package facts

import (
	"strings"
	"unicode"
)

var protoExtractor = &Extractor{
	ID: "proto", Version: 2,
	Match:   func(p string) bool { return ext(p) == ".proto" },
	Extract: extractProto,
}

// extractProto reads a .proto file with a small tokenizer: package, imports, services with their rpcs, and
// messages and enums (nested ones as Outer.Inner). Services and rpcs carry their lines, as declarations.
func extractProto(src []byte) Facts {
	f := Facts{Lang: "proto"}
	toks, lns := protoTokens(string(src))
	// closing finds the line of the brace that closes the one at token i.
	closing := func(i int) int {
		depth := 0
		for j := i; j < len(toks); j++ {
			switch toks[j] {
			case "{":
				depth++
			case "}":
				if depth--; depth == 0 {
					return lns[j]
				}
			}
		}
		return lns[len(lns)-1]
	}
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
			if t == "service" {
				f.symAt("proto-service", full, "", lns[i])
				f.Symbols[len(f.Symbols)-1].End = closing(i + 2)
			} else {
				f.sym("proto-"+t, full, "")
			}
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
			f.symAt("proto-rpc", stack[len(stack)-1].name+"."+name, req+" -> "+resp, lns[i])
			end := lns[min(j, len(lns)-1)] // its ";", or the "{" of its options
			if next(j) == "{" {
				end = closing(j)
			}
			f.Symbols[len(f.Symbols)-1].End = end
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
// comments, and the line each token is on.
func protoTokens(s string) ([]string, []int) {
	var toks []string
	var lns []int
	line := 1
	add := func(t string) {
		toks = append(toks, t)
		lns = append(lns, line)
	}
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
				return toks, lns
			}
			line += strings.Count(s[i:i+end+4], "\n")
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
			add(`"` + s[i+1:j] + `"`)
			line += strings.Count(s[i:j], "\n")
			i = j + 1
		case unicode.IsSpace(rune(c)):
			if c == '\n' {
				line++
			}
			i++
		case isIdent(c):
			j := i
			for j < len(s) && (isIdent(s[j]) || s[j] == '.') {
				j++
			}
			add(s[i:j])
			i = j
		default:
			add(string(c))
			i++
		}
	}
	return toks, lns
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
