package main

import (
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/store"
)

// SearchDocument is a post as the search index keeps it: a draft is its author's alone to find.
func SearchDocument(row store.Row) *searchpb.SearchDocument {
	post := toPost(row)

	return &searchpb.SearchDocument{
		Type:      searchpb.RecordType_RECORD_TYPE_POST,
		Id:        post.GetId(),
		Author:    post.GetAuthor(),
		CreatedAt: post.GetCreatedAt(),
		Draft:     !post.GetPublished(),
		Owner:     post.GetAuthor(),
		Title:     post.GetTitle(),
		Body:      post.GetBody(),
	}
}
