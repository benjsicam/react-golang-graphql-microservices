// Package model holds the GraphQL types of the gateway that are not generated: the records of the microservices and
// the custom scalars.
package model

// User is a user as the users service returns it. The password hash is never exposed in the schema: it is only read
// for the current-password checks.
type User struct {
	ID        string
	Name      string
	Email     EmailAddress
	Age       *UnsignedInt
	CreatedAt DateTime
	UpdatedAt DateTime
	Version   int
	// Own marks the account of the request itself (the one it signs up, signs in to, refreshes or changes), whose email
	// the schema shows although the request's cookies may not name it yet
	Own bool
}

// Post is a post as the posts service returns it, with its author's id.
type Post struct {
	ID        string
	Title     string
	Body      string
	Published bool
	Author    string
	CreatedAt DateTime
	UpdatedAt DateTime
	Version   int
}

// Comment is a comment as the comments service returns it, with the ids of its author and its post. PostDraft and
// PostAuthor, which the schema leaves out, tell who may read it: the comments of a draft are its author's alone.
type Comment struct {
	ID         string
	Text       string
	Author     string
	Post       string
	CreatedAt  DateTime
	UpdatedAt  DateTime
	Version    int
	PostDraft  bool
	PostAuthor string
}

// A post, a comment and a user are each a SearchResult.

func (Post) IsSearchResult()    {}
func (Comment) IsSearchResult() {}
func (User) IsSearchResult()    {}
