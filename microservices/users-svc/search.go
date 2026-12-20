package main

import (
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/store"
)

// SearchDocument is a user as the search index keeps it: by name, never by email.
func SearchDocument(row store.Row) *searchpb.SearchDocument {
	user := toUser(row)

	return &searchpb.SearchDocument{
		Type:      searchpb.RecordType_RECORD_TYPE_USER,
		Id:        user.GetId(),
		CreatedAt: user.GetCreatedAt(),
		Name:      user.GetName(),
	}
}
