package limits

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"
)

func check(query string) error {
	if err := (Extension{}).MutateOperationParameters(context.Background(), &graphql.RawParams{Query: query}); err != nil {
		return err
	}

	return nil
}

// Every sample operation fits in the depth, alias and directive limits, and is valid against the schema. (The file
// as a whole is over the token limit, which applies to a request's document.)
func TestExamplesFit(t *testing.T) {
	schemaSource, err := os.ReadFile("../../schema.graphql")
	if err != nil {
		t.Fatal(err)
	}

	schema := gqlparser.MustLoadSchema(&ast.Source{Name: "schema.graphql", Input: string(schemaSource)})

	examples, err := os.ReadFile("../../graph/examples.graphql")
	if err != nil {
		t.Fatal(err)
	}

	doc, parseErr := parser.ParseQuery(&ast.Source{Input: string(examples)})
	if parseErr != nil {
		t.Fatal(parseErr)
	}

	if errs := validator.ValidateWithRules(schema, doc, nil); len(errs) > 0 {
		t.Fatalf("examples are not valid: %v", errs)
	}

	if len(doc.Operations) == 0 {
		t.Fatal("no examples")
	}

	for _, op := range doc.Operations {
		if err := Check(doc, op); err != nil {
			t.Errorf("%s: %v", op.Name, err)
		}
	}
}

func TestLimits(t *testing.T) {
	aliases := []string{}
	for i := range Aliases + 1 {
		aliases = append(aliases, fmt.Sprintf("a%d: postCount", i))
	}

	tests := map[string]string{
		fmt.Sprintf("Query depth limit of %d exceeded", Depth):           `{ me { ` + strings.Repeat("posts { edges { node { author { ", 3) + "id" + strings.Repeat(" } } } }", 3) + ` } }`,
		fmt.Sprintf("Aliases limit of %d exceeded", Aliases):             "{ " + strings.Join(aliases, " ") + " }",
		fmt.Sprintf("Directives limit of %d exceeded", Directives):       `{ postCount ` + strings.Repeat("@include(if: true) ", Directives+1) + `}`,
		fmt.Sprintf("Token limit of %d exceeded", Tokens):                `{ ` + strings.Repeat("postCount ", Tokens) + `}`,
		fmt.Sprintf("Query depth limit of %d exceeded", Depth) + " (fr)": `{ ...A } fragment A on Query { me { ` + strings.Repeat("posts { edges { node { author { ", 3) + "id" + strings.Repeat(" } } } }", 3) + ` } }`,
	}

	for message, query := range tests {
		err := check(query)
		if err == nil || !strings.Contains(err.Error(), strings.TrimSuffix(message, " (fr)")) {
			t.Errorf("%s: got %v", message, err)
		}
	}
}

func TestIntrospectionIsNotDeep(t *testing.T) {
	query := `{ __schema { types { fields { type { ofType { ofType { ofType { ofType { ofType { ofType { ofType { name } } } } } } } } } } } }`
	if err := check(query); err != nil {
		t.Fatal(err)
	}
}

func TestUnparsableDocumentsAreLeftToGqlgen(t *testing.T) {
	if err := check(`{ postCount `); err != nil {
		t.Fatal(err)
	}
}
