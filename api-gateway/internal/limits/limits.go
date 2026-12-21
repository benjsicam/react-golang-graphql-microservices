// Package limits bounds the size of an operation, so that one request cannot make the gateway and the microservices do
// unbounded work. With the page size limit of connection fields (querybuild.MaxPageSize), they bound how many records
// one request can ask for. They leave room for every sample operation in graph/examples.graphql, which the tests
// check against them.
package limits

import (
	"context"
	"strings"

	"github.com/99designs/gqlgen/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/lexer"
	"github.com/vektah/gqlparser/v2/parser"
)

const (
	// Tokens is the most lexical tokens a document may have, checked before it is parsed.
	Tokens = 1000
	// Depth is the deepest nesting of fields, e.g. user { posts { edges { node { comments ... } } } }.
	Depth = 10
	// Aliases is the most aliases an operation may use.
	Aliases = 15
	// Directives is the most directives an operation may use.
	Directives = 50
)

// Extension enforces the limits on every operation, over HTTP and WebSocket alike.
type Extension struct{}

var (
	_ graphql.HandlerExtension          = Extension{}
	_ graphql.OperationParameterMutator = Extension{}
)

// ExtensionName names the extension.
func (Extension) ExtensionName() string { return "OperationLimits" }

// Validate accepts any schema.
func (Extension) Validate(graphql.ExecutableSchema) error { return nil }

// MutateOperationParameters refuses a document of too many tokens before it is parsed, then one whose operation is
// too deep or uses too many aliases or directives before it is validated, so that validation does not do the work
// the limits are there to avoid. A document that does not parse, or names no operation it has, is left to gqlgen.
func (Extension) MutateOperationParameters(_ context.Context, params *graphql.RawParams) *gqlerror.Error {
	if CountTokens(params.Query, Tokens+1) > Tokens {
		return gqlerror.Errorf("Syntax Error: Token limit of %d exceeded.", Tokens)
	}

	doc, err := parser.ParseQuery(&ast.Source{Input: params.Query})
	if err != nil {
		return nil //nolint:nilerr // gqlgen reports the syntax error
	}

	var op *ast.OperationDefinition
	if params.OperationName != "" {
		op = doc.Operations.ForName(params.OperationName)
	} else if len(doc.Operations) == 1 {
		op = doc.Operations[0]
	}

	if op == nil {
		return nil
	}

	return Check(doc, op)
}

// Check checks an operation of a parsed document against the depth, alias and directive limits.
func Check(doc *ast.QueryDocument, op *ast.OperationDefinition) *gqlerror.Error {
	c := counter{fragments: doc.Fragments}

	depth := c.depth(op.SelectionSet, 0, map[string]bool{})
	if depth > Depth {
		return gqlerror.Errorf("Syntax Error: Query depth limit of %d exceeded, found %d.", Depth, depth)
	}

	c.count(op.SelectionSet, map[string]bool{})
	c.directives += len(op.Directives)

	if c.aliases > Aliases {
		return gqlerror.Errorf("Syntax Error: Aliases limit of %d exceeded, found %d.", Aliases, c.aliases)
	}

	if c.directives > Directives {
		return gqlerror.Errorf("Syntax Error: Directives limit of %d exceeded, found %d.", Directives, c.directives)
	}

	return nil
}

// CountTokens counts the lexical tokens of a document, comments left out, stopping at max. A document the lexer
// cannot read is left to the parser to refuse.
func CountTokens(query string, max int) int {
	l := lexer.New(&ast.Source{Input: query})
	count := 0

	for count < max {
		token, err := l.ReadToken()
		if err != nil || token.Kind == lexer.EOF {
			break
		}

		if token.Kind != lexer.Comment {
			count++
		}
	}

	return count
}

type counter struct {
	fragments  ast.FragmentDefinitionList
	aliases    int
	directives int
}

// The depth of a selection set whose parent is at the given depth: fields count, fragments do not, and introspection
// fields (__schema, __type, __typename) are left out, as GraphiQL's introspection query is deep.
func (c *counter) depth(set ast.SelectionSet, parent int, visiting map[string]bool) int {
	deepest := parent

	for _, selection := range set {
		var depth int

		switch s := selection.(type) {
		case *ast.Field:
			if strings.HasPrefix(s.Name, "__") {
				continue
			}

			depth = c.depth(s.SelectionSet, parent+1, visiting)
		case *ast.InlineFragment:
			depth = c.depth(s.SelectionSet, parent, visiting)
		case *ast.FragmentSpread:
			fragment := c.fragments.ForName(s.Name)
			if fragment == nil || visiting[s.Name] {
				continue
			}

			visiting[s.Name] = true
			depth = c.depth(fragment.SelectionSet, parent, visiting)
			delete(visiting, s.Name)
		}

		deepest = max(deepest, depth)
	}

	return deepest
}

// Counts the aliases and directives of a selection set, with those of the fragments it spreads, each time it spreads
// them.
func (c *counter) count(set ast.SelectionSet, visiting map[string]bool) {
	for _, selection := range set {
		switch s := selection.(type) {
		case *ast.Field:
			if s.Alias != "" && s.Alias != s.Name {
				c.aliases++
			}

			c.directives += len(s.Directives)
			c.count(s.SelectionSet, visiting)
		case *ast.InlineFragment:
			c.directives += len(s.Directives)
			c.count(s.SelectionSet, visiting)
		case *ast.FragmentSpread:
			c.directives += len(s.Directives)

			fragment := c.fragments.ForName(s.Name)
			if fragment == nil || visiting[s.Name] {
				continue
			}

			visiting[s.Name] = true
			c.directives += len(fragment.Directives)
			c.count(fragment.SelectionSet, visiting)
			delete(visiting, s.Name)
		}
	}
}
