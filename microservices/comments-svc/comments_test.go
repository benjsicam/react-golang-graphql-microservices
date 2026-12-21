package main

import (
	"reflect"
	"testing"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commentpb"
)

func TestUpdateDataChangesTheTextOnly(t *testing.T) {
	text, other := "Edited", "0193b3a4-7c1e-7cc0-8000-00000000000b"
	comment := &commentpb.Comment{Text: &text, Author: &other, Post: &other, PostDraft: true, PostAuthor: &other}

	if got, want := updateData(comment), map[string]any{"text": text}; !reflect.DeepEqual(got, want) {
		t.Errorf("updateData = %v, want %v", got, want)
	}

	if got := updateData(nil); len(got) != 0 {
		t.Errorf("updateData(nil) = %v, want nothing", got)
	}
}
