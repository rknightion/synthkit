// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"fmt"
	"maps"
	"slices"
	"text/template"
	"text/template/parse"
)

func (p *parser) logSelector() *queryExpr {
	x := &queryExpr{op: "stream", typ: stream, selector: true, matchers: p.matchers()}
	if len(x.matchers) == 0 {
		p.fail("LogQL needs an explicit stream selector")
	}
	var unwrapped bool
	for p.take("|") {
		if unwrapped {
			p.fail("pipeline stages after unwrap are not supported")
		}
		var s logStage
		switch {
		case p.take("keep"):
			s = logStage{op: "keep", keys: p.keys()}
		case p.take("drop"):
			s = logStage{op: "drop", keys: p.keys()}
		case p.take("unwrap"):
			s = logStage{op: "unwrap", keys: []string{p.ident(false)}}
			unwrapped = true
		case p.take("label_format"):
			s = logStage{op: "label_format", formats: []labelFormat{p.format()}}
			for p.take(",") {
				s.formats = append(s.formats, p.format())
			}
			var dests []string
			for _, f := range s.formats {
				dests = append(dests, f.dest)
			}
			if !distinct(dests) {
				p.fail("duplicate label_format target")
			}
		default:
			s = logStage{op: "filter", filter: p.filter(1)}
		}
		x.stages = append(x.stages, s)
	}
	p.rangeSuffix(x)
	if unwrapped {
		if x.typ != matrix {
			p.fail("unwrap requires an explicit range window")
		}
		x.typ = unwrappedMatrix
	}
	return x
}

func (p *parser) filter(minPrec int) *labelFilter {
	p.depth++
	if p.depth > 128 {
		p.fail("filter nesting exceeds limit")
	}
	defer func() { p.depth-- }()
	var left *labelFilter
	if p.take("(") {
		left = p.filter(1)
		p.expect(")")
	} else {
		left = &labelFilter{match: p.match(p.ident(false))}
	}
	for p.at("or") || p.at("and") {
		op := p.tok.text
		prec := precedence[op]
		if prec < minPrec {
			break
		}
		p.next()
		left = &labelFilter{op: op, args: []*labelFilter{left, p.filter(prec + 1)}}
	}
	return left
}

func (p *parser) format() labelFormat {
	out := labelFormat{dest: p.ident(false)}
	p.expect("=")
	if p.tok.kind == "ident" {
		out.value = p.ident(false)
		out.rename = true
		out.sources = []string{out.value}
		return out
	}
	out.value = p.stringValue()
	var err error
	out.sources, err = templateReads(out.value)
	if err != nil {
		p.fail(err.Error())
	}
	return out
}

var knownTemplateFuncs = []string{
	"eq", "ne", "ge", "and", "or", "not", "urlquery", "replace", "regexReplaceAll", "unixEpochMillis", "__timestamp__",
	"toDate", "float64", "fromJson", "default", "add", "sub", "trunc",
}

func templateReads(src string) ([]string, error) {
	allowed := map[string]any{}
	for _, name := range knownTemplateFuncs {
		allowed[name] = func(...any) any { return nil }
	}
	t, err := template.New("label_format").Funcs(allowed).Parse(src)
	if err != nil {
		return nil, fmt.Errorf("invalid or unsupported label_format template")
	}
	if len(t.Templates()) != 1 {
		return nil, fmt.Errorf("template definitions are not supported")
	}
	keys := map[string]bool{}
	var walk func(parse.Node, bool) error
	walk = func(n parse.Node, localDot bool) error {
		visit := func(child parse.Node) error { return walk(child, localDot) }
		switch n := n.(type) {
		case *parse.ListNode:
			if n == nil {
				return nil
			}
			for _, c := range n.Nodes {
				if err := visit(c); err != nil {
					return err
				}
			}
		case *parse.ActionNode:
			return visit(n.Pipe)
		case *parse.IfNode:
			if err := visit(n.Pipe); err != nil {
				return err
			}
			if err := visit(n.List); err != nil {
				return err
			}
			return visit(n.ElseList)
		case *parse.RangeNode:
			// A range changes dot. Only the pinned JSON-array conversion is admitted.
			if len(n.Pipe.Cmds) != 1 || len(n.Pipe.Cmds[0].Args) != 2 || len(n.Pipe.Decl) != 0 || n.ElseList != nil {
				return fmt.Errorf("unsupported label_format range")
			}
			ident, ok := n.Pipe.Cmds[0].Args[0].(*parse.IdentifierNode)
			if !ok || ident.Ident != "fromJson" {
				return fmt.Errorf("unsupported label_format range input")
			}
			if err := visit(n.Pipe); err != nil {
				return err
			}
			return walk(n.List, true)
		case *parse.PipeNode:
			if n.IsAssign {
				return fmt.Errorf("unsupported label_format variable reassignment")
			}
			if len(n.Decl) > 0 {
				if len(n.Decl) != 1 || len(n.Cmds) != 1 || len(n.Cmds[0].Args) != 3 {
					return fmt.Errorf("unsupported label_format variable declaration")
				}
				ident, ok := n.Cmds[0].Args[0].(*parse.IdentifierNode)
				if !ok || ident.Ident != "toDate" {
					return fmt.Errorf("unsupported label_format variable origin")
				}
			}
			for _, cmd := range n.Cmds {
				if err := visit(cmd); err != nil {
					return err
				}
			}
		case *parse.CommandNode:
			for _, arg := range n.Args {
				if err := visit(arg); err != nil {
					return err
				}
			}
		case *parse.IdentifierNode:
			if allowed[n.Ident] == nil {
				return fmt.Errorf("unsupported label_format function")
			}
		case *parse.FieldNode:
			if localDot || len(n.Ident) != 1 {
				return fmt.Errorf("unsupported label_format field scope")
			}
			keys[n.Ident[0]] = true
		case *parse.DotNode:
			if !localDot {
				return fmt.Errorf("whole-record label_format input is not supported")
			}
		case *parse.VariableNode:
			if n.Ident[0] == "$" || len(n.Ident) > 2 || len(n.Ident) == 2 && n.Ident[1] != "IsZero" && n.Ident[1] != "Before" {
				return fmt.Errorf("unsupported label_format variable access")
			}
		case *parse.TextNode, *parse.StringNode, *parse.NumberNode, *parse.BoolNode, *parse.BreakNode:
			// Literal template output or control flow, not a telemetry field.
		default:
			return fmt.Errorf("unsupported label_format syntax (%T)", n)
		}
		return nil
	}
	if err := walk(t.Tree.Root, false); err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(keys)), nil
}
