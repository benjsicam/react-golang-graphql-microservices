package store

import (
	"testing"

	"github.com/benjsicam/react-golang-graphql-microservices/internal/query"
)

func TestUpdateStatementChecksTheConditionAgain(t *testing.T) {
	model := query.NewModel("public", "comments",
		query.Field{Name: "id", Column: "id", Type: query.UUID},
		query.Field{Name: "post", Column: "post", Type: query.UUID},
		query.Field{Name: "postDraft", Column: "post_draft", Type: query.Bool},
	)
	s := New(nil, model, nil, Options{})
	post := "7b0e8f9c-4d1a-4f6e-9b2a-1c3d5e7f9a0b"

	statement, values, err := s.updateStatement(map[string]any{"post": post}, []string{`"post_draft" = $1`}, []any{true}, []string{"c1", "c2"})
	if err != nil {
		t.Fatalf("updateStatement: %v", err)
	}

	want := `UPDATE "public"."comments" SET "post_draft" = $1 WHERE "post" = $2 AND id = ANY($3::uuid[])`
	if statement != want {
		t.Fatalf("statement = %s, want %s", statement, want)
	}

	if len(values) != 3 || values[1] != post {
		t.Fatalf("values = %v, want the assignment, the condition's post and the ids", values)
	}
}
