// Package directives is a copy of the proposed go/ast.ExtractDirectives
// (https://github.com/jba/go/tree/annotation-support), so that this
// prototype builds with a released Go toolchain.
package directives

import (
	"go/ast"
	"go/token"
	"strings"
	"unicode"
)

// ExtractDirectives returns the directives for the given tool in f
// (see [ast.ParseDirective]), grouped by the node they apply to.
//
// Directives are associated with nodes as comments are by [ast.NewCommentMap],
// using f.Comments. Within each list, directives are in source order.
//
// If tool is empty, ExtractDirectives returns the directives for all tools.
// A tool name that is not valid for a directive matches no directives.
//
// A line comment that begins with "//tool:", where tool is a valid tool name
// (the given one, if tool is not empty), but that is not a valid directive,
// is malformed. For example, "//tool:" alone, "//tool: name" and
// "//tool:Name" are malformed. A malformed directive is included in the map
// as a Directive with an empty Name, whose Args holds the text following
// the colon, without leading or trailing space.
func ExtractDirectives(fset *token.FileSet, f *ast.File, tool string) map[ast.Node][]ast.Directive {
	m := make(map[ast.Node][]ast.Directive)
	for node, groups := range ast.NewCommentMap(fset, f, f.Comments) {
		for _, g := range groups {
			for _, c := range g.List {
				d, ok := ast.ParseDirective(c.Slash, c.Text)
				if !ok {
					d, ok = parseMalformedDirective(c.Slash, c.Text)
				}
				if ok && (tool == "" || d.Tool == tool) {
					m[node] = append(m[node], d)
				}
			}
		}
	}
	return m
}

// parseMalformedDirective reports whether c, which is not a valid
// directive, begins with "//tool:" for some valid tool name.
// If so, it returns a Directive with an empty Name.
func parseMalformedDirective(pos token.Pos, c string) (ast.Directive, bool) {
	rest, ok := strings.CutPrefix(c, "//")
	if !ok {
		return ast.Directive{}, false
	}
	tool, rest, ok := strings.Cut(rest, ":")
	if !ok || tool == "" || !validDirectiveTool(tool) {
		return ast.Directive{}, false
	}
	args := strings.TrimLeftFunc(rest, unicode.IsSpace)
	argsPos := pos + token.Pos(len(c)-len(args))
	args = strings.TrimRightFunc(args, unicode.IsSpace)
	return ast.Directive{Tool: tool, Args: args, Slash: pos, ArgsPos: argsPos}, true
}

// validDirectiveTool reports whether tool is empty or a valid directive tool name.
func validDirectiveTool(tool string) bool {
	for i := range len(tool) {
		if !isalnum(tool[i]) {
			return false
		}
	}
	return true
}

func isalnum(b byte) bool {
	return 'a' <= b && b <= 'z' || '0' <= b && b <= '9'
}
