package main

import (
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/store"
)

// SearchDocument is a comment as the search index keeps it: one on a draft is the draft's author's alone to find.
func SearchDocument(row store.Row) *searchpb.SearchDocument {
	comment := toComment(row)

	return &searchpb.SearchDocument{
		Type:      searchpb.RecordType_RECORD_TYPE_COMMENT,
		Id:        comment.GetId(),
		Author:    comment.GetAuthor(),
		Post:      comment.GetPost(),
		CreatedAt: comment.GetCreatedAt(),
		Draft:     comment.GetPostDraft(),
		Owner:     comment.GetPostAuthor(),
		Text:      comment.GetText(),
	}
}
