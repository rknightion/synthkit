// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// This parser admits only the pinned boards' dialect. AST nodes keep selector, pipeline,
// aggregation and join boundaries; flattening fields would let an unrelated operand satisfy them.
type matcher struct{ key, op, value string }
type labelFilter struct {
	op    string
	match matcher
	args  []*labelFilter
}
type labelFormat struct {
	dest, value string
	rename      bool
	sources     []string
}
type logStage struct {
	op      string
	filter  *labelFilter
	keys    []string
	formats []labelFormat
}
type queryExpr struct {
	op, value, grouping, window, offset string
	by, on, include, reads, writes      []string
	args                                []*queryExpr
	typ                                 valueType
	selector, withBool                  bool
	matchers                            []matcher
	stages                              []logStage
}
type valueType byte

const (
	scalar          valueType = 's'
	quoted          valueType = 'q'
	vector          valueType = 'v'
	matrix          valueType = 'm'
	stream          valueType = 'l'
	unwrappedMatrix valueType = 'u'
)

type token struct {
	kind, text string
	at         int
}
type parser struct {
	src, lang  string
	pos, depth int
	tok        token
}
type parseError struct {
	offset int
	reason string
}

func (e parseError) Error() string { return fmt.Sprintf("byte %d: %s", e.offset, e.reason) }

func parseQuery(lang, expr string) (_ *queryExpr, err error) {
	// Syntax errors abort at the first unsupported token. Do not recover implementation panics.
	defer func() {
		if r := recover(); r != nil {
			if p, ok := r.(parseError); ok {
				err = p
				return
			}
			panic(r)
		}
	}()
	if lang != "prometheus" && lang != "loki" {
		return nil, fmt.Errorf("unsupported query language %q", lang)
	}
	p := parser{src: expr, lang: lang}
	p.next()
	var out *queryExpr
	if lang == "prometheus" && p.take("label_values") {
		p.expect("(")
		x := p.metric(p.ident(true))
		if x.typ != vector {
			p.fail("label_values needs an instant selector")
		}
		p.expect(",")
		key := p.ident(false)
		p.expect(")")
		out = &queryExpr{op: "label_values", args: []*queryExpr{x}, typ: vector, reads: []string{key}}
	} else {
		out = p.expr(1)
	}
	if p.tok.kind != "eof" {
		p.fail("unexpected trailing syntax")
	}
	if out.typ != vector && out.typ != stream {
		p.fail("query does not return an instant vector or log stream")
	}
	return out, nil
}

func (p *parser) fail(reason string) { panic(parseError{p.tok.at, reason}) }
func (p *parser) next() {
	for p.pos < len(p.src) && strings.ContainsRune(" \n\r\t", rune(p.src[p.pos])) {
		p.pos++
	}
	a := p.pos
	if a == len(p.src) {
		p.tok = token{kind: "eof", at: a}
		return
	}
	b := p.src[a]
	p.tok = token{at: a}
	switch {
	case b == '"' || b == '`':
		for i := a + 1; i < len(p.src); i++ {
			if b == '"' && p.src[i] == '\\' {
				i++
				continue
			}
			if p.src[i] != b {
				continue
			}
			raw := p.src[a : i+1]
			val := raw[1 : len(raw)-1]
			if b == '"' {
				var err error
				val, err = strconv.Unquote(raw)
				if err != nil {
					p.fail("invalid quoted string")
				}
			}
			p.tok, p.pos = token{"string", val, a}, i+1
			return
		}
		p.fail("unterminated quoted string")
	case letter(b) || b == ':':
		p.pos++
		for p.pos < len(p.src) && (letter(p.src[p.pos]) || digit(p.src[p.pos]) || p.src[p.pos] == ':') {
			p.pos++
		}
		p.tok = token{"ident", p.src[a:p.pos], a}
	case digit(b) || b == '.':
		p.pos++
		for p.pos < len(p.src) && (letter(p.src[p.pos]) || digit(p.src[p.pos]) || p.src[p.pos] == '.') {
			p.pos++
		}
		p.tok = token{"number", p.src[a:p.pos], a}
	case b == '$':
		p.pos++
		if strings.HasPrefix(p.src[a:], "${__from}") {
			p.pos = a + len("${__from}")
		} else {
			for p.pos < len(p.src) && (letter(p.src[p.pos]) || digit(p.src[p.pos])) {
				p.pos++
			}
		}
		p.tok = token{"macro", p.src[a:p.pos], a}
	case strings.ContainsRune("{}[],()+-*/|=~!<>", rune(b)):
		p.pos++
		if p.pos < len(p.src) {
			pair := p.src[a : p.pos+1]
			switch pair {
			case "=~", "!~", "==", "!=", ">=", "<=":
				p.pos++
			}
		}
		p.tok = token{"symbol", p.src[a:p.pos], a}
	default:
		p.fail("unsupported query token")
	}
}
func letter(b byte) bool           { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '_' }
func digit(b byte) bool            { return b >= '0' && b <= '9' }
func (p *parser) at(s string) bool { return p.tok.kind != "string" && p.tok.text == s }
func (p *parser) take(s string) bool {
	if !p.at(s) {
		return false
	}
	p.next()
	return true
}
func (p *parser) expect(s string) {
	if !p.take(s) {
		p.fail("expected " + s)
	}
}
func (p *parser) ident(metric bool) string {
	s := p.tok.text
	if p.tok.kind != "ident" || (!metric && strings.Contains(s, ":")) {
		p.fail("expected a label or metric identifier")
	}
	p.next()
	return s
}
func (p *parser) stringValue() string {
	if p.tok.kind != "string" {
		p.fail("expected a quoted literal")
	}
	s := p.tok.text
	p.next()
	return s
}

var durationPart = regexp.MustCompile(`^([0-9]+)(ms|[ywdhms])`)

var durationUnits = map[string]uint64{
	"y": uint64(365 * 24 * time.Hour), "w": uint64(7 * 24 * time.Hour),
	"d": uint64(24 * time.Hour), "h": uint64(time.Hour), "m": uint64(time.Minute),
	"s": uint64(time.Second), "ms": uint64(time.Millisecond),
}

// The unit-bearing literal subset follows Prometheus's ParseDuration: canonical units,
// longest first with no duplicates, bounded by signed nanoseconds. Range positivity
// is separate from duration syntax because an offset may be zero or negative.
// https://github.com/prometheus/common/blob/v0.74.0/model/time.go
// https://github.com/prometheus/prometheus/blob/v3.7.3/promql/parser/generated_parser.y
func literalDuration(s string) (uint64, error) {
	if s == "0" {
		return 0, nil
	}
	var ns uint64
	previous := uint64(math.MaxInt64)
	for s != "" {
		parts := durationPart.FindStringSubmatch(s)
		if parts == nil {
			return 0, fmt.Errorf("invalid duration syntax")
		}
		s = s[len(parts[0]):]
		unit := durationUnits[parts[2]]
		if unit >= previous {
			return 0, fmt.Errorf("duration units must be in descending order without repeats")
		}
		previous = unit
		count, err := strconv.ParseUint(parts[1], 10, 64)
		if err != nil || count > (math.MaxInt64-ns)/unit {
			return 0, fmt.Errorf("duration out of range")
		}
		ns += count * unit
	}
	return ns, nil
}

func (p *parser) duration(window bool) string {
	var sign string
	if p.lang == "prometheus" && (p.at("+") || !window && p.at("-")) {
		sign = p.tok.text
		p.next()
	}
	s := p.tok.text
	switch p.tok.kind {
	case "macro":
		switch s {
		case "$__range", "$__interval", "$__rate_interval":
		case "$__auto":
			if p.lang != "loki" {
				p.fail("Loki duration macro used in PromQL")
			}
		default:
			p.fail("unsupported duration macro")
		}
	case "number":
		ns, err := literalDuration(s)
		if err != nil {
			p.fail(err.Error())
		}
		if window && ns == 0 {
			p.fail("range duration must be greater than zero")
		}
	default:
		p.fail("expected a duration")
	}
	p.next()
	return sign + s
}
func (p *parser) labels() []string {
	p.expect("(")
	keys := []string{}
	if !p.at(")") {
		keys = p.keys()
	}
	p.expect(")")
	return keys
}
func (p *parser) keys() []string {
	keys := []string{p.ident(false)}
	for p.take(",") {
		keys = append(keys, p.ident(false))
	}
	if !distinct(keys) {
		p.fail("duplicate label key")
	}
	return keys
}

var precedence = map[string]int{"or": 1, "and": 2, "unless": 2, "==": 3, "!=": 3, "<": 3, ">": 3, "<=": 3, ">=": 3, "+": 4, "-": 4, "*": 5, "/": 5}

func (p *parser) expr(minPrec int) *queryExpr {
	p.depth++
	if p.depth > 128 {
		p.fail("expression nesting exceeds limit")
	}
	defer func() { p.depth-- }()
	left := p.term()
	for {
		op := p.tok.text
		prec := precedence[op]
		if prec < minPrec || p.tok.kind == "string" {
			return left
		}
		p.next()
		x := &queryExpr{op: op, typ: left.typ}
		if p.take("bool") {
			if p.lang != "prometheus" || prec != 3 {
				p.fail("bool modifier requires a PromQL comparison")
			}
			x.withBool = true
		}
		if p.take("on") {
			x.on = p.labels()
		}
		if p.at("group_left") || p.at("group_right") {
			if x.on == nil || prec <= 2 {
				p.fail("grouping without a supported vector match")
			}
			x.grouping = p.tok.text
			p.next()
			// A parenthesised next operand is not an include list unless it contains only labels.
			if p.at("(") && p.looksLikeLabels() {
				x.include = p.labels()
			}
			for _, key := range x.include {
				if slices.Contains(x.on, key) {
					p.fail("label appears in both on and group include lists")
				}
			}
		}
		right := p.expr(prec + 1)
		if prec == 3 && left.typ == scalar && right.typ == scalar && !x.withBool {
			p.fail("scalar comparison requires bool")
		}
		if (left.typ != scalar && left.typ != vector) || (right.typ != scalar && right.typ != vector) {
			p.fail("binary operator requires an instant vector or scalar on each side")
		}
		if (prec <= 2 || x.on != nil) && (left.typ != vector || right.typ != vector) {
			p.fail("vector matching requires two instant vectors")
		}
		if right.typ == vector {
			x.typ = vector
		}
		x.args = []*queryExpr{left, right}
		left = x
	}
}

func (p *parser) looksLikeLabels() bool {
	look := *p
	look.next()
	if look.at(")") {
		return true
	}
	for look.tok.kind == "ident" {
		look.next()
		if look.at(")") {
			return true
		}
		if !look.take(",") {
			return false
		}
	}
	return false
}

func (p *parser) term() *queryExpr {
	if p.take("(") {
		x := p.expr(1)
		p.expect(")")
		return x
	}
	if p.at("{") && p.lang == "loki" {
		return p.logSelector()
	}
	if p.tok.kind == "string" {
		return &queryExpr{typ: quoted, value: p.stringValue()}
	}
	if p.lang == "prometheus" && p.take("${__from}") {
		return &queryExpr{typ: scalar, value: "${__from}"}
	}
	if p.tok.kind == "number" {
		s := p.tok.text
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			p.fail("invalid scalar literal")
		}
		p.next()
		return &queryExpr{typ: scalar, value: s}
	}
	name := p.ident(true)
	if p.at("(") || p.at("by") {
		return p.call(name)
	}
	if p.lang == "prometheus" {
		return p.metric(name)
	}
	p.fail("expected a LogQL function or stream selector")
	return nil
}

var functions = map[string]string{
	"sum": "v", "max": "v", "min": "v", "count": "v", "avg": "v", "topk": "sv",
	"increase": "m", "rate": "m", "max_over_time": "m", "min_over_time": "m", "count_over_time": "m",
	"timestamp": "v", "time": "", "histogram_quantile": "sv", "label_replace": "vqqqq",
	"label_join": "vqqq+", "round": "vs?", "year": "v?", "month": "v?", "day_of_month": "v?",
}
var aggregates = map[string]bool{"sum": true, "max": true, "min": true, "count": true, "avg": true, "topk": true}

func (p *parser) call(name string) *queryExpr {
	sig, ok := functions[name]
	if !ok {
		p.fail("unsupported query function " + name)
	}
	if p.lang == "loki" && !aggregates[name] && name != "count_over_time" && name != "min_over_time" && name != "max_over_time" && name != "label_replace" {
		p.fail("unsupported LogQL function " + name)
	}
	if p.lang == "prometheus" && name == "count_over_time" {
		p.fail("unsupported PromQL function " + name)
	}
	if p.lang == "loki" && (name == "max_over_time" || name == "min_over_time") {
		sig = "u"
	}
	x := &queryExpr{op: name, typ: vector}
	if p.take("by") {
		if !aggregates[name] {
			p.fail("unexpected prefix grouping")
		}
		x.by = p.labels()
	}
	p.expect("(")
	if !p.at(")") {
		x.args = append(x.args, p.expr(1))
		for p.take(",") {
			x.args = append(x.args, p.expr(1))
		}
	}
	p.expect(")")
	if p.take("by") {
		if x.by != nil || (p.lang != "loki" || name != "max_over_time" && name != "min_over_time") {
			p.fail("unsupported postfix grouping")
		}
		x.by = p.labels()
	}
	minN, maxN := len(sig), len(sig)
	if strings.HasSuffix(sig, "?") {
		sig = sig[:len(sig)-1]
		minN, maxN = len(sig)-1, len(sig)
	}
	if strings.HasSuffix(sig, "+") {
		sig = sig[:len(sig)-1]
		minN, maxN = len(sig), len(x.args)
	}
	if len(x.args) < minN || len(x.args) > maxN {
		p.fail("invalid number of arguments to " + name)
	}
	for i, arg := range x.args {
		if arg.typ != valueType(sig[min(i, len(sig)-1)]) {
			p.fail("invalid argument type to " + name)
		}
	}
	if name == "time" {
		x.typ = scalar
	}
	if name == "label_replace" || name == "label_join" {
		x.writes = []string{x.args[1].value}
		if name == "label_replace" {
			x.reads = []string{x.args[3].value}
			p.checkRegex(x.args[4].value)
		} else {
			for _, a := range x.args[3:] {
				x.reads = append(x.reads, a.value)
			}
		}
		for _, key := range append(append([]string{}, x.reads...), x.writes...) {
			if !promName.MatchString(key) || strings.Contains(key, ":") {
				p.fail("invalid label function key")
			}
		}
	}
	return x
}

func (p *parser) checkRegex(value string) {
	if _, err := regexp.Compile(value); err != nil {
		p.fail("invalid regular expression")
	}
}
func (p *parser) match(key string) matcher {
	op := p.tok.text
	if p.tok.kind != "symbol" || op != "=" && op != "!=" && op != "=~" && op != "!~" {
		p.fail("expected a supported label matcher")
	}
	p.next()
	s := p.stringValue()
	if op == "=~" || op == "!~" {
		p.checkRegex(s)
	}
	return matcher{key, op, s}
}
func (p *parser) matchers() []matcher {
	p.expect("{")
	var matchers []matcher
	if !p.at("}") {
		matchers = append(matchers, p.match(p.ident(false)))
		for p.take(",") {
			matchers = append(matchers, p.match(p.ident(false)))
		}
	}
	p.expect("}")
	return matchers
}
func (p *parser) metric(name string) *queryExpr {
	x := &queryExpr{op: name, typ: vector, selector: true}
	if p.at("{") {
		x.matchers = p.matchers()
	}
	for _, m := range x.matchers {
		if m.key == "__name__" {
			p.fail("explicit __name__ matcher is outside the admitted metric scope")
		}
	}
	p.rangeSuffix(x)
	if p.take("offset") {
		x.offset = p.duration(false)
	}
	return x
}
func (p *parser) rangeSuffix(x *queryExpr) {
	if p.take("[") {
		x.window = p.duration(true)
		x.typ = matrix
		p.expect("]")
	}
}
