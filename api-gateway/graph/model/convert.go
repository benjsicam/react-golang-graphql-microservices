package model

import (
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commentpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/postpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/userpb"
)

// UserFrom is the user of a users-svc message.
func UserFrom(u *userpb.User) *User {
	if u == nil {
		return nil
	}

	user := &User{
		ID:        u.GetId(),
		Name:      u.GetName(),
		Email:     EmailAddress(u.GetEmail()),
		CreatedAt: DateTime(u.GetCreatedAt()),
		UpdatedAt: DateTime(u.GetUpdatedAt()),
		Version:   int(u.GetVersion()),
	}

	if u.Age != nil {
		age := UnsignedInt(u.GetAge())
		user.Age = &age
	}

	return user
}

// PostFrom is the post of a posts-svc message.
func PostFrom(p *postpb.Post) *Post {
	if p == nil {
		return nil
	}

	return &Post{
		ID:        p.GetId(),
		Title:     p.GetTitle(),
		Body:      p.GetBody(),
		Published: p.GetPublished(),
		Author:    p.GetAuthor(),
		CreatedAt: DateTime(p.GetCreatedAt()),
		UpdatedAt: DateTime(p.GetUpdatedAt()),
		Version:   int(p.GetVersion()),
	}
}

// CommentFrom is the comment of a comments-svc message.
func CommentFrom(c *commentpb.Comment) *Comment {
	if c == nil {
		return nil
	}

	return &Comment{
		ID:         c.GetId(),
		Text:       c.GetText(),
		Author:     c.GetAuthor(),
		Post:       c.GetPost(),
		CreatedAt:  DateTime(c.GetCreatedAt()),
		UpdatedAt:  DateTime(c.GetUpdatedAt()),
		Version:    int(c.GetVersion()),
		PostDraft:  c.GetPostDraft(),
		PostAuthor: c.GetPostAuthor(),
	}
}

// PageInfoFrom is the page info of a commons.PageInfo message.
func PageInfoFrom(p *commonspb.PageInfo) *PageInfo {
	return &PageInfo{
		StartCursor:     p.GetStartCursor(),
		EndCursor:       p.GetEndCursor(),
		HasNextPage:     p.GetHasNextPage(),
		HasPreviousPage: p.GetHasPreviousPage(),
	}
}

// UsersConnectionFrom is the connection of a page of users.
func UsersConnectionFrom(p *userpb.FindUsersPayload) *UsersConnection {
	edges := make([]*UserEdge, len(p.GetEdges()))
	for i, edge := range p.GetEdges() {
		edges[i] = &UserEdge{Node: UserFrom(edge.GetNode()), Cursor: edge.GetCursor()}
	}

	return &UsersConnection{Edges: edges, PageInfo: PageInfoFrom(p.GetPageInfo())}
}

// PostsConnectionFrom is the connection of a page of posts.
func PostsConnectionFrom(p *postpb.FindPostsPayload) *PostsConnection {
	edges := make([]*PostEdge, len(p.GetEdges()))
	for i, edge := range p.GetEdges() {
		edges[i] = &PostEdge{Node: PostFrom(edge.GetNode()), Cursor: edge.GetCursor()}
	}

	return &PostsConnection{Edges: edges, PageInfo: PageInfoFrom(p.GetPageInfo())}
}

// CommentsConnectionFrom is the connection of a page of comments.
func CommentsConnectionFrom(p *commentpb.FindCommentsPayload) *CommentsConnection {
	edges := make([]*CommentEdge, len(p.GetEdges()))
	for i, edge := range p.GetEdges() {
		edges[i] = &CommentEdge{Node: CommentFrom(edge.GetNode()), Cursor: edge.GetCursor()}
	}

	return &CommentsConnection{Edges: edges, PageInfo: PageInfoFrom(p.GetPageInfo())}
}
