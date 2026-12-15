package facts

import (
	"regexp"
	"strings"
)

// HTTP client calls: "GET /cart" refs (http-calls) for the requests code makes, read from the call's method and
// URL. A URL is read as far as the file shows it: string literals, concatenation, string formatting and
// interpolation, and a variable assigned earlier in the file (followed a few steps). Whatever stays unknown is
// written {}: a base URL held in a variable ({}/cart), a path segment from a variable (/product/{}). Calls whose
// path can't be told at all are left out.

// httpClient is one form of HTTP client call in a language: a pattern that ends at the call's "(", the method
// (fixed, or from a group of the pattern), and which argument is the URL.
type httpClient struct {
	re     *regexp.Regexp
	method string // fixed method, or "" to read it from group 1 (or from the call, see methodIn)
	arg    int
	first  bool // the call's "(" is the first in the pattern, not the last
}

var httpClients = map[string][]httpClient{
	"python": {
		{re: regexp.MustCompile(`(?i)\b\w*(?:client|session|requests|httpx|http|api)\w*\.(get|post|put|delete|patch|head)\s*\(`)},
	},
	"js": {
		{re: regexp.MustCompile(`\bfetch\s*\(`), method: "fetch"},
		{re: regexp.MustCompile(`(?i)\b\w*(?:axios|client|http|api|request|got)\w*\.(get|post|put|delete|patch|head)\s*\(`)},
	},
	"java": {
		{re: regexp.MustCompile(`\bHttpRequest\.newBuilder\s*\(`), method: "builder"},
		{re: regexp.MustCompile(`(?i)\b\w*rest\w*\.(get|post|put|delete|patch)(?:ForObject|ForEntity|ForLocation)?\s*\(`)},
		{re: regexp.MustCompile(`\.(get|post|put|delete|patch)\(\)\s*\.uri\s*\(`)},
	},
	"csharp": {
		{re: regexp.MustCompile(`\.(Get|Post|Put|Delete|Patch)(?:String|FromJson|AsJson|ByteArray|Stream)?Async\s*\(`)},
		{re: regexp.MustCompile(`\bnew\s+HttpRequestMessage\s*\(\s*HttpMethod\.(\w+)\s*,`), arg: 1, first: true},
	},
}

var (
	fetchMethodRe   = regexp.MustCompile(`method\s*:\s*['"](\w+)['"]`)
	builderMethodRe = regexp.MustCompile(`\.(GET|POST|PUT|DELETE|HEAD)\s*\(|\.method\s*\(\s*"(\w+)"`)
	interpRe        = regexp.MustCompile(`\$\{[^}]*\}|\{[^}]*\}`)
	formatVerbRe    = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z]`)
	identRe         = regexp.MustCompile(`^[A-Za-z_$][\w$]*(\.[A-Za-z_$][\w$]*)*$`)
	wrapCallRe      = regexp.MustCompile(`^(?:new\s+)?(?:URI\.create|URI|URL|Uri)\s*\(`)
	formatCallRe    = regexp.MustCompile(`^(?:String\.format|fmt\.Sprintf|string\.Format)\s*\(`)
)

// httpClientCalls adds the http-calls refs of source s in lang ("python", "js", "java", "csharp").
func httpClientCalls(f *Facts, s, lang string) {
	for _, c := range httpClients[lang] {
		for _, m := range c.re.FindAllStringSubmatchIndex(s, -1) {
			open := m[0] + strings.LastIndexByte(s[m[0]:m[1]], '(') // the call's "("
			if c.first {
				open = m[0] + strings.IndexByte(s[m[0]:m[1]], '(')
			}
			if lang == "python" && strings.HasPrefix(strings.TrimSpace(s[strings.LastIndex(s[:m[0]], "\n")+1:m[0]]), "@") {
				continue // a route decorator, not a call
			}
			args, end := callArgs(s, open)
			method, url := "", ""
			switch c.method {
			case "fetch":
				method = "GET"
				if mm := fetchMethodRe.FindStringSubmatch(s[open:end]); mm != nil {
					method = mm[1]
				}
				url = nth(args, 0)
			case "builder":
				// HttpRequest.newBuilder(URI.create(url))…POST(…)…build(), or .uri(URI.create(url)) on the way.
				stop := strings.Index(s[open:], ".build()")
				if stop < 0 || stop > 2000 {
					continue
				}
				chain := s[open : open+stop]
				method = "GET"
				if mm := builderMethodRe.FindStringSubmatch(chain); mm != nil {
					method = mm[1] + mm[2]
				}
				url = nth(args, 0)
				if i := strings.Index(chain, ".uri("); url == "" && i >= 0 {
					a, _ := callArgs(s, open+i+4)
					url = nth(a, 0)
				}
			default:
				method = s[m[2]:m[3]]
				url = nth(args, c.arg)
			}
			if url == "" {
				continue
			}
			if p, ok := urlPath(exprURL(url, s, m[0], lang, 0)); ok {
				f.refAt("http-calls", strings.ToUpper(method)+" "+p, 1+strings.Count(s[:m[0]], "\n"))
			}
		}
	}
}

func nth(xs []string, i int) string {
	if i < len(xs) {
		return strings.TrimSpace(xs[i])
	}
	return ""
}

// callArgs reads the arguments of the call whose "(" is at open, and where it ends (after its ")").
func callArgs(s string, open int) ([]string, int) {
	depth, quote := 0, byte(0)
	for i := open; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth--; depth == 0 {
				return splitTop(s[open+1:i], ','), i + 1
			}
		}
	}
	return nil, len(s)
}

// splitTop splits s at sep where it is outside quotes and brackets.
func splitTop(s string, sep byte) []string {
	var out []string
	depth, quote, start := 0, byte(0), 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// exprURL reads a URL expression as text, with {} for what the file doesn't tell. at is where the expression is
// used: a variable is read from its last assignment before that.
func exprURL(e, s string, at int, lang string, depth int) string {
	var b strings.Builder
	for _, part := range splitTop(e, '+') {
		b.WriteString(exprPart(strings.TrimSpace(part), s, at, lang, depth))
	}
	return b.String()
}

func exprPart(p, s string, at int, lang string, depth int) string {
	for len(p) > 1 && p[0] == '(' && p[len(p)-1] == ')' {
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	// Python's "...{}...".format(…) is the literal with its fields unknown.
	if lang == "python" {
		if i := strings.LastIndex(p, ".format("); i > 0 && strings.HasSuffix(p, ")") {
			p = p[:i]
		}
	}
	if lit, interp, ok := strLit(p, lang); ok {
		if interp {
			lit = interpRe.ReplaceAllString(lit, "{}")
		}
		return lit
	}
	if loc := wrapCallRe.FindStringIndex(p); loc != nil {
		args, _ := callArgs(p, loc[1]-1)
		return exprURL(nth(args, 0), s, at, lang, depth)
	}
	if loc := formatCallRe.FindStringIndex(p); loc != nil {
		args, _ := callArgs(p, loc[1]-1)
		if lit, _, ok := strLit(nth(args, 0), lang); ok {
			return formatVerbRe.ReplaceAllString(lit, "{}")
		}
	}
	if identRe.MatchString(p) && depth < 3 {
		if rhs, pos := lastAssign(s, p, at); rhs != "" {
			return exprURL(rhs, s, pos, lang, depth+1)
		}
	}
	return "{}"
}

// strLit reads a string literal, and whether it interpolates (f"…", $"…", `…${x}…`).
func strLit(p, lang string) (string, bool, bool) {
	i := 0
	for i < 2 && i < len(p) && strings.ContainsRune("fFrRbBuU$@", rune(p[i])) {
		i++
	}
	if i > 0 && (i >= len(p) || p[i] != '"' && p[i] != '\'') {
		i = 0
	}
	interp := strings.ContainsAny(p[:i], "fF$")
	p = p[i:]
	if len(p) < 2 {
		return "", false, false
	}
	q := p[0]
	if q != '"' && q != '\'' && q != '`' || p[len(p)-1] != q {
		return "", false, false
	}
	if q == '`' {
		interp = true
	}
	return p[1 : len(p)-1], interp, true
}

// lastAssign finds the last "name = expr" (or "name := expr", "const name = expr", "String name = expr") before
// at, and returns expr and where it is.
func lastAssign(s, name string, at int) (string, int) {
	re := regexp.MustCompile(`(?:^|[^\w$.])` + regexp.QuoteMeta(name) + `\s*(?::\s*[\w<>\[\]?, ]+\s*)?:?=\s*([^=\n;][^\n;]*)`)
	rhs, pos := "", -1
	for _, m := range re.FindAllStringSubmatchIndex(s[:at], -1) {
		rhs, pos = s[m[2]:m[3]], m[2]
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rhs), "{")), pos
}

// urlPath is the path of a URL read with {} for what is unknown: "http://{}/cart" and "{}/cart" give /cart, "/"
// alone gives /; a segment holding {} becomes {}. A URL whose path can't be told gives false.
func urlPath(u string) (string, bool) {
	u = strings.TrimSpace(u)
	var p string
	switch {
	case strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://"):
		rest := u[strings.Index(u, "//")+2:]
		p = "/"
		if i := strings.IndexAny(rest, "/?#"); i >= 0 {
			p = rest[i:]
		}
	case strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//"):
		p = u
	case strings.HasPrefix(u, "{}/"):
		p = u[2:]
	default:
		return "", false
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if p == "" || p[0] != '/' {
		p = "/" + p
	}
	segs := strings.Split(p, "/")
	for i, sg := range segs {
		if strings.Contains(sg, "{}") {
			segs[i] = "{}"
		}
	}
	return strings.Join(segs, "/"), true
}
