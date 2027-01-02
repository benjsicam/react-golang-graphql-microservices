//go:build e2e

// Package e2e runs the API end to end against a running stack: the gateway at GATEWAY_URL (http://localhost:3000 by
// default) with every microservice behind it, as `make up` or `make dev` starts them. Run with `make e2e`.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func gatewayURL() string {
	if url := os.Getenv("GATEWAY_URL"); url != "" {
		return strings.TrimRight(url, "/")
	}

	return "http://localhost:3000"
}

type gqlError struct {
	Message    string         `json:"message"`
	Extensions map[string]any `json:"extensions"`
}

type response struct {
	Data   map[string]any `json:"data"`
	Errors []gqlError     `json:"errors"`
	Status int            `json:"-"`
	Header http.Header    `json:"-"`
}

type client struct {
	t    *testing.T
	http *http.Client
}

func newClient(t *testing.T) *client {
	jar, _ := cookiejar.New(nil)

	return &client{t: t, http: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

func (c *client) do(req *http.Request) *response {
	c.t.Helper()

	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("request failed: %v", err)
	}
	defer res.Body.Close()

	body, _ := io.ReadAll(res.Body)
	out := &response{Status: res.StatusCode, Header: res.Header}

	if len(body) > 0 && strings.Contains(res.Header.Get("Content-Type"), "json") {
		if err := json.Unmarshal(body, out); err != nil {
			c.t.Fatalf("not JSON (%d): %s", res.StatusCode, body)
		}
	}

	return out
}

func (c *client) gql(query string, variables map[string]any) *response {
	c.t.Helper()

	body, _ := json.Marshal(map[string]any{"query": query, "variables": variables})
	req, _ := http.NewRequest(http.MethodPost, gatewayURL()+"/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	return c.do(req)
}

// ok runs an operation that must succeed, and returns its data.
func (c *client) ok(query string, variables map[string]any) map[string]any {
	c.t.Helper()

	res := c.gql(query, variables)
	if len(res.Errors) > 0 || res.Data == nil {
		c.t.Fatalf("operation failed (%d): %+v", res.Status, res.Errors)
	}

	return res.Data
}

func path(value any, keys ...any) any {
	for _, key := range keys {
		switch k := key.(type) {
		case string:
			m, _ := value.(map[string]any)
			value = m[k]
		case int:
			l, _ := value.([]any)
			if k >= len(l) {
				return nil
			}
			value = l[k]
		}
	}

	return value
}

func code(res *response) string {
	if len(res.Errors) == 0 {
		return ""
	}

	c, _ := res.Errors[0].Extensions["code"].(string)

	return c
}

const signup = `mutation($data: SignupUserInput!) { signup(data: $data) { user { id name email age } } }`

func newUser(t *testing.T, name string) (*client, string, string) {
	t.Helper()

	email := fmt.Sprintf("%s-%d@example.com", strings.ToLower(name), time.Now().UnixNano())

	return signupAs(t, name, email)
}

// signupAs is a client signed in to a new account, and the account's id and email.
func signupAs(t *testing.T, name, email string) (*client, string, string) {
	t.Helper()

	c := newClient(t)
	data := c.ok(signup, map[string]any{"data": map[string]any{"name": name, "email": email, "password": "correct horse battery"}})
	c.ok(`mutation($data: LoginUserInput!) { login(data: $data) { user { id } } }`, map[string]any{"data": map[string]any{"email": email, "password": "correct horse battery"}})

	return c, path(data, "signup", "user", "id").(string), email
}

func TestHealth(t *testing.T) {
	c := newClient(t)

	req, _ := http.NewRequest(http.MethodGet, gatewayURL()+"/healthz", nil)
	if res := c.do(req); res.Status != http.StatusOK {
		t.Fatalf("liveness: %d", res.Status)
	}

	req, _ = http.NewRequest(http.MethodGet, gatewayURL()+"/readyz", nil)
	if res := c.do(req); res.Status != http.StatusOK {
		t.Fatalf("readiness: %d", res.Status)
	}
}

func TestHardening(t *testing.T) {
	c := newClient(t)

	t.Run("CSRF", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, gatewayURL()+"/", strings.NewReader(`{"query":"mutation { logout }"}`))
		req.Header.Set("Content-Type", "text/plain")

		res := c.do(req)
		if res.Status != http.StatusForbidden || res.Errors[0].Message != "Required CSRF header(s) not present" {
			t.Fatalf("text/plain POST: %d %+v", res.Status, res.Errors)
		}

		req, _ = http.NewRequest(http.MethodGet, gatewayURL()+"/?query=%7BpostCount%7D", nil)
		if res := c.do(req); res.Status != http.StatusForbidden {
			t.Fatalf("GET without the header: %d", res.Status)
		}

		req.Header.Set("x-graphql-yoga-csrf", "1")
		if res := c.do(req); res.Status != http.StatusOK || path(res.Data, "postCount") == nil {
			t.Fatalf("GET with the header: %d %+v", res.Status, res.Errors)
		}

		req, _ = http.NewRequest(http.MethodGet, gatewayURL()+"/?query=mutation%7Blogout%7D", nil)
		req.Header.Set("x-graphql-yoga-csrf", "1")
		if res := c.do(req); res.Status != http.StatusMethodNotAllowed {
			t.Fatalf("mutation over GET: %d", res.Status)
		}
	})

	t.Run("security headers and request id", func(t *testing.T) {
		res := c.gql(`{ postCount }`, nil)
		if res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("X-Frame-Options") != "SAMEORIGIN" || res.Header.Get("X-Request-Id") == "" {
			t.Fatalf("headers: %v", res.Header)
		}
	})

	t.Run("body limit", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{"query": "{ postCount }", "variables": map[string]any{"padding": strings.Repeat("x", 1024*1024)}})
		req, _ := http.NewRequest(http.MethodPost, gatewayURL()+"/", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		if res := c.do(req); res.Status != http.StatusRequestEntityTooLarge {
			t.Fatalf("status %d", res.Status)
		}
	})

	limits := map[string][2]string{
		"depth":      {`{ me { ` + strings.Repeat("posts { edges { node { author { ", 3) + "id" + strings.Repeat(" } } } }", 3) + ` } }`, "Query depth limit of 10 exceeded"},
		"directives": {`{ postCount ` + strings.Repeat("@include(if: true) ", 51) + `}`, "Directives limit of 50 exceeded"},
		"tokens":     {`{ ` + strings.Repeat("postCount ", 1000) + `}`, "Token limit of 1000 exceeded"},
	}

	aliases := []string{}
	for i := range 16 {
		aliases = append(aliases, fmt.Sprintf("a%d: postCount", i))
	}
	limits["aliases"] = [2]string{"{ " + strings.Join(aliases, " ") + " }", "Aliases limit of 15 exceeded"}

	for name, limit := range limits {
		t.Run("limit "+name, func(t *testing.T) {
			res := c.gql(limit[0], nil)
			if len(res.Errors) == 0 || !strings.Contains(res.Errors[0].Message, limit[1]) {
				t.Fatalf("%+v", res.Errors)
			}
		})
	}
}

func TestAuthAndProfile(t *testing.T) {
	c, id, email := newUser(t, "Jane")

	if me := c.ok(`{ me { id email } }`, nil); path(me, "me", "id") != id || path(me, "me", "email") != email {
		t.Fatalf("me: %v", me)
	}

	data := c.ok(`mutation { updateProfile(data: { name: "Jane Doe", age: 30 }) { user { name age } } }`, nil)
	if path(data, "updateProfile", "user", "name") != "Jane Doe" || path(data, "updateProfile", "user", "age") != float64(30) {
		t.Fatalf("updateProfile: %v", data)
	}

	if res := c.gql(signup, map[string]any{"data": map[string]any{"name": "Other", "email": email, "password": "correct horse battery"}}); len(res.Errors) == 0 {
		t.Fatal("signed up twice with one email")
	}

	// Signups at the same time with one email: one account, and the others told the email is taken
	raceEmail := fmt.Sprintf("race-%d@example.com", time.Now().UnixNano())
	results := make(chan *response, 4)

	for range 4 {
		go func() {
			results <- newClient(t).gql(signup, map[string]any{"data": map[string]any{"name": "Race", "email": raceEmail, "password": "correct horse battery"}})
		}()
	}

	created := 0
	for range 4 {
		res := <-results
		switch {
		case len(res.Errors) == 0:
			created++
		case res.Errors[0].Message != "Email taken":
			t.Fatalf("concurrent signup: %+v", res.Errors)
		}
	}

	if created != 1 {
		t.Fatalf("%d accounts for one email", created)
	}

	c.ok(`mutation { logout }`, nil)

	if res := c.gql(`{ me { id } }`, nil); code(res) != "UNAUTHENTICATED" {
		t.Fatalf("me after logout: %+v", res.Errors)
	}

	if res := c.gql(`mutation($data: LoginUserInput!) { login(data: $data) { user { id } } }`, map[string]any{"data": map[string]any{"email": email, "password": "wrong password!"}}); len(res.Errors) == 0 {
		t.Fatal("logged in with a wrong password")
	}

	data = c.ok(`mutation($data: LoginUserInput!) { login(data: $data) { user { id } } }`, map[string]any{"data": map[string]any{"email": email, "password": "correct horse battery"}})
	if path(data, "login", "user", "id") != id {
		t.Fatalf("login: %v", data)
	}

	c.ok(`mutation { refreshToken { user { id } } }`, nil)
	c.ok(`mutation { updatePassword(data: { currentPassword: "correct horse battery", newPassword: "new horse battery", confirmPassword: "new horse battery" }) { user { id } } }`, nil)
	c.ok(`{ me { id } }`, nil)

	if data := c.ok(`mutation { deleteAccount { count } }`, nil); path(data, "deleteAccount", "count") != float64(1) {
		t.Fatalf("deleteAccount: %v", data)
	}
}

func TestPostsAndComments(t *testing.T) {
	word := fmt.Sprintf("zebra%d", time.Now().UnixNano())
	// The author's name holds a word to search for, and their email no word of the name, so that only an indexed email
	// could find them by it
	author, authorID, authorEmail := signupAs(t, "Author "+word, fmt.Sprintf("writer-%d@example.com", time.Now().UnixNano()))
	reader, readerID, _ := newUser(t, "Reader")

	created := author.ok(`mutation { createPost(data: { title: "Hello Go", body: "Written in Go", published: true }) { post { id title published author { id } } } }`, nil)
	postID := path(created, "createPost", "post", "id").(string)

	if path(created, "createPost", "post", "author", "id") != authorID {
		t.Fatalf("createPost: %v", created)
	}

	// A subscriber sees the reader's comment
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ws, _, err := websocket.Dial(ctx, strings.Replace(gatewayURL(), "http", "ws", 1)+"/", &websocket.DialOptions{Subprotocols: []string{"graphql-transport-ws"}})
	if err != nil {
		t.Fatalf("websocket: %v", err)
	}
	defer func() { _ = ws.CloseNow() }()

	_ = wsjson.Write(ctx, ws, map[string]any{"type": "connection_init"})

	var message map[string]any
	if err := wsjson.Read(ctx, ws, &message); err != nil || message["type"] != "connection_ack" {
		t.Fatalf("connection_init: %v %v", message, err)
	}

	_ = wsjson.Write(ctx, ws, map[string]any{"id": "1", "type": "subscribe", "payload": map[string]any{
		"query":     `subscription($post: ID!) { commentAdded(post: $post) { text author { id name } post { id title } } }`,
		"variables": map[string]any{"post": postID},
	}})
	time.Sleep(300 * time.Millisecond)

	comment := reader.ok(`mutation($post: ID!) { createComment(data: { post: $post, text: "Nice!" }) { comment { id text } } }`, map[string]any{"post": postID})
	commentID := path(comment, "createComment", "comment", "id").(string)

	for {
		if err := wsjson.Read(ctx, ws, &message); err != nil {
			t.Fatalf("no event: %v", err)
		}

		if message["type"] == "next" {
			break
		}
	}

	if event := path(message, "payload", "data", "commentAdded"); path(event, "text") != "Nice!" || path(event, "author", "id") != readerID || path(event, "post", "title") != "Hello Go" {
		t.Fatalf("event: %v", message)
	}

	// Nested reads go through the loaders
	data := reader.ok(`query($id: ID!) { post(id: $id) { title author { name posts { edges { node { id } } } } comments { edges { node { text author { id } } } } } }`, map[string]any{"id": postID})
	if path(data, "post", "comments", "edges", 0, "node", "author", "id") != readerID || path(data, "post", "author", "posts", "edges", 0, "node", "id") != postID {
		t.Fatalf("post: %v", data)
	}

	// An author's email is theirs alone to read, and so is a visitor's view of it
	authorOf := `query($id: ID!) { post(id: $id) { author { email } } }`
	for name, c := range map[string]*client{"another user": reader, "a visitor": newClient(t)} {
		if email := path(c.ok(authorOf, map[string]any{"id": postID}), "post", "author", "email"); email != nil {
			t.Fatalf("%s read the author's email: %v", name, email)
		}
	}

	if email := path(author.ok(authorOf, map[string]any{"id": postID}), "post", "author", "email"); email != authorEmail {
		t.Fatalf("the author's own email: %v", email)
	}

	// Only the author may change a post or a comment
	if res := reader.gql(`mutation($id: ID!) { updatePost(id: $id, data: { title: "Mine" }) { post { id } } }`, map[string]any{"id": postID}); len(res.Errors) == 0 {
		t.Fatal("a reader changed the post")
	}

	if res := author.gql(`mutation($id: ID!) { updateComment(id: $id, data: { text: "Mine" }) { comment { id } } }`, map[string]any{"id": commentID}); len(res.Errors) == 0 {
		t.Fatal("the author changed the reader's comment")
	}

	// Unpublishing sends an explicit false
	data = author.ok(`mutation($id: ID!) { updatePost(id: $id, data: { published: false }) { post { published version } } }`, map[string]any{"id": postID})
	if path(data, "updatePost", "post", "published") != false || path(data, "updatePost", "post", "version") != float64(1) {
		t.Fatalf("unpublish: %v", data)
	}

	// Pagination
	for i := range 3 {
		author.ok(`mutation($title: String!) { createPost(data: { title: $title, body: "b", published: false }) { post { id } } }`, map[string]any{"title": fmt.Sprintf("Draft %d", i)})
	}

	first := author.ok(`{ myPosts(first: 2, orderBy: [{ title: asc }]) { pageInfo { endCursor hasNextPage } edges { node { title } } } }`, nil)
	if path(first, "myPosts", "edges", 1, "node", "title") != "Draft 1" || path(first, "myPosts", "pageInfo", "hasNextPage") != true {
		t.Fatalf("first page: %v", first)
	}

	next := author.ok(`query($after: String) { myPosts(first: 2, after: $after, orderBy: [{ title: asc }]) { pageInfo { hasNextPage hasPreviousPage } edges { node { title } } } }`, map[string]any{"after": path(first, "myPosts", "pageInfo", "endCursor")})
	if path(next, "myPosts", "edges", 0, "node", "title") != "Draft 2" || path(next, "myPosts", "pageInfo", "hasNextPage") != false {
		t.Fatalf("next page: %v", next)
	}

	// Drafts are private: only their author sees them, however they are asked for
	draftID := path(author.ok(`mutation { createPost(data: { title: "Secret draft", body: "b", published: false }) { post { id } } }`, nil), "createPost", "post", "id").(string)
	visitor := newClient(t)
	drafts := `query($id: ID!, $author: ID!) {
		posts(where: { published: { equals: false } }) { edges { node { id } } }
		postCount(where: { published: { equals: false }, author: { equals: $author } })
		user(id: $author) { posts { edges { node { id } } } }
		post(id: $id) { id }
	}`

	for name, c := range map[string]*client{"visitor": visitor, "reader": reader} {
		res := c.gql(`{ posts(where: { published: { equals: false } }) { edges { node { id } } } postCount(where: { published: { equals: false } }) }`, nil)
		if len(res.Errors) > 0 || len(path(res.Data, "posts", "edges").([]any)) != 0 || path(res.Data, "postCount") != float64(0) {
			t.Fatalf("%s sees drafts: %+v %v", name, res.Errors, res.Data)
		}

		if res := c.gql(`query($id: ID!) { post(id: $id) { id } }`, map[string]any{"id": draftID}); code(res) != "NOT_FOUND" {
			t.Fatalf("%s fetched a draft: %+v", name, res.Errors)
		}
	}

	if res := reader.gql(`query($id: ID!) { user(id: $id) { posts { edges { node { id published } } } } }`, map[string]any{"id": authorID}); len(res.Errors) > 0 {
		t.Fatalf("user posts: %+v", res.Errors)
	} else {
		for _, edge := range path(res.Data, "user", "posts", "edges").([]any) {
			if path(edge, "node", "published") != true {
				t.Fatalf("a reader sees the author's drafts: %v", res.Data)
			}
		}
	}

	if res := reader.gql(`mutation($post: ID!) { createComment(data: { post: $post, text: "Found it" }) { comment { id } } }`, map[string]any{"post": draftID}); code(res) != "BAD_USER_INPUT" {
		t.Fatalf("commented on a draft: %+v", res.Errors)
	}

	mine := author.ok(drafts, map[string]any{"id": draftID, "author": authorID})
	if path(mine, "post", "id") != draftID || path(mine, "postCount").(float64) < 1 || len(path(mine, "posts", "edges").([]any)) < 1 {
		t.Fatalf("the author does not see their drafts: %v", mine)
	}

	// Paging goes one way at a time; last alone is the end of the list
	if res := author.gql(`{ myPosts(first: 2, before: "x") { edges { cursor } } }`, nil); code(res) != "BAD_USER_INPUT" {
		t.Fatalf("first with before: %+v", res.Errors)
	}

	last := author.ok(`{ myPosts(last: 2, orderBy: [{ title: asc }]) { pageInfo { hasNextPage hasPreviousPage } edges { node { title } } } }`, nil)
	if path(last, "myPosts", "edges", 1, "node", "title") != "Secret draft" || path(last, "myPosts", "pageInfo", "hasNextPage") != false || path(last, "myPosts", "pageInfo", "hasPreviousPage") != true {
		t.Fatalf("last page: %v", last)
	}

	search := reader.ok(`{ postCount(q: "hello go") }`, nil)
	if search["postCount"].(float64) < 0 {
		t.Fatalf("search: %v", search)
	}

	if res := reader.gql(`{ posts(first: 101) { edges { cursor } } }`, nil); len(res.Errors) == 0 {
		t.Fatal("a page over the maximum size")
	}

	// Search runs with these accounts, since the suite signs up as many as one address may in an hour (signupPerIp)
	checkSearch(t, word, author, authorID, authorEmail, reader)

	if data := reader.ok(`mutation($id: ID!) { deleteComment(id: $id) { count } }`, map[string]any{"id": commentID}); path(data, "deleteComment", "count") != float64(1) {
		t.Fatalf("deleteComment: %v", data)
	}

	if data := author.ok(`mutation($id: ID!) { deletePost(id: $id) { count } }`, map[string]any{"id": postID}); path(data, "deletePost", "count") != float64(1) {
		t.Fatalf("deletePost: %v", data)
	}

	if res := reader.gql(`query($id: ID!) { post(id: $id) { id } }`, map[string]any{"id": postID}); code(res) != "NOT_FOUND" {
		t.Fatalf("deleted post: %+v", res.Errors)
	}
}

// The comments of a draft are its author's alone to read; deleting a post deletes its comments, and deleting an
// account deletes the user's posts and comments, and the comments on those posts.
func TestDraftCommentsAndCascades(t *testing.T) {
	author, authorID, _ := newUser(t, "Drafter")
	reader, readerID, _ := newUser(t, "Commenter")

	created := author.ok(`mutation { createPost(data: { title: "Soon a draft", body: "Then gone", published: true }) { post { id } } }`, nil)
	postID := path(created, "createPost", "post", "id").(string)

	commented := reader.ok(`mutation($post: ID!) { createComment(data: { post: $post, text: "First" }) { comment { id } } }`, map[string]any{"post": postID})
	commentID := path(commented, "createComment", "comment", "id").(string)

	const onPost = `query($post: ID!) { commentCount(where: { post: { equals: $post } }) comments(where: { post: { equals: $post } }) { edges { node { id } } } }`

	count := func(c *client) float64 {
		t.Helper()

		data := c.ok(onPost, map[string]any{"post": postID})
		if float64(len(path(data, "comments", "edges").([]any))) != data["commentCount"] {
			t.Fatalf("the list and the count disagree: %v", data)
		}

		return data["commentCount"].(float64)
	}

	anonymous := newClient(t)

	if count(reader) != 1 || count(anonymous) != 1 {
		t.Fatal("the comment of a published post is not visible")
	}

	author.ok(`mutation($id: ID!) { updatePost(id: $id, data: { published: false }) { post { id } } }`, map[string]any{"id": postID})

	if count(reader) != 0 || count(anonymous) != 0 {
		t.Fatal("others read the comments of a draft")
	}

	if count(author) != 1 {
		t.Fatal("the author of a draft does not see its comments")
	}

	if data := reader.ok(`query($id: ID!) { user(id: $id) { comments { edges { node { id } } } } }`, map[string]any{"id": readerID}); len(path(data, "user", "comments", "edges").([]any)) != 0 {
		t.Fatalf("a user's comments include those of another user's draft: %v", data)
	}

	author.ok(`mutation($id: ID!) { updatePost(id: $id, data: { published: true }) { post { id } } }`, map[string]any{"id": postID})

	if count(reader) != 1 {
		t.Fatal("publishing a draft again does not show its comments")
	}

	// Input limits: the same in every implementation of this API
	for name, query := range map[string]string{
		"a title over 200 characters":    `mutation { createPost(data: { title: "` + strings.Repeat("t", 201) + `", body: "b", published: true }) { post { id } } }`,
		"a comment over 2000 characters": `mutation($post: ID!) { createComment(data: { post: $post, text: "` + strings.Repeat("c", 2001) + `" }) { comment { id } } }`,
		"a blank comment":                `mutation($post: ID!) { createComment(data: { post: $post, text: "" }) { comment { id } } }`,
		"a name over 100 characters":     `mutation { updateProfile(data: { name: "` + strings.Repeat("n", 101) + `" }) { user { id } } }`,
	} {
		if res := reader.gql(query, map[string]any{"post": postID}); code(res) != "BAD_USER_INPUT" {
			t.Errorf("%s: %+v", name, res.Errors)
		}
	}

	// bcrypt reads 72 bytes at most: a longer password is refused rather than cut short (signups are rate limited,
	// so this changes a password instead)
	long := strings.Repeat("p", 73)
	if res := reader.gql(`mutation($password: String!) { updatePassword(data: { currentPassword: "correct horse battery", newPassword: $password, confirmPassword: $password }) { user { id } } }`, map[string]any{"password": long}); code(res) != "BAD_USER_INPUT" {
		t.Errorf("a password over 72 bytes: %+v", res.Errors)
	}

	// Deleting the post deletes its comments
	author.ok(`mutation($id: ID!) { deletePost(id: $id) { count } }`, map[string]any{"id": postID})

	if count(author) != 0 {
		t.Fatal("the comments of a deleted post remain")
	}

	if res := reader.gql(`mutation($id: ID!) { deleteComment(id: $id) { count } }`, map[string]any{"id": commentID}); len(res.Errors) == 0 && path(res.Data, "deleteComment", "count") != float64(0) {
		t.Fatalf("the comment of a deleted post could still be deleted: %v", res.Data)
	}

	// Deleting an account deletes the user's posts and comments, and the comments others left on those posts
	kept := author.ok(`mutation { createPost(data: { title: "Mine", body: "Gone with me", published: true }) { post { id } } }`, nil)
	keptID := path(kept, "createPost", "post", "id").(string)
	reader.ok(`mutation($post: ID!) { createComment(data: { post: $post, text: "On the author's post" }) { comment { id } } }`, map[string]any{"post": keptID})

	other := reader.ok(`mutation { createPost(data: { title: "The reader's", body: "Stays", published: true }) { post { id } } }`, nil)
	otherID := path(other, "createPost", "post", "id").(string)
	author.ok(`mutation($post: ID!) { createComment(data: { post: $post, text: "The author's comment" }) { comment { id } } }`, map[string]any{"post": otherID})

	author.ok(`mutation { deleteAccount { count } }`, nil)

	if data := reader.ok(`query($author: ID!, $posts: [ID!]) { postCount(where: { author: { equals: $author } }) byAuthor: commentCount(where: { author: { equals: $author } }) onPosts: commentCount(where: { post: { in: $posts } }) }`, map[string]any{"author": authorID, "posts": []string{keptID}}); data["postCount"] != float64(0) || data["byAuthor"] != float64(0) || data["onPosts"] != float64(0) {
		t.Fatalf("a deleted account left records behind: %v", data)
	}

	if res := reader.gql(`{ me { id } }`, nil); len(res.Errors) > 0 {
		t.Fatalf("deleting another account signed the reader out: %+v", res.Errors)
	}
}

const search = `query($q: String!, $types: [SearchType!]) {
  search(q: $q, types: $types) {
    totalCount
    edges { node { __typename ... on Post { id } ... on Comment { id } ... on User { id } } highlights { field parts { text match } } }
  }
}`

// searchOnce is what a search finds, as type and id.
func searchOnce(c *client, q string) []string {
	c.t.Helper()

	var found []string

	edges, _ := path(c.ok(search, map[string]any{"q": q}), "search", "edges").([]any)
	for _, edge := range edges {
		found = append(found, fmt.Sprintf("%s %s", path(edge, "node", "__typename"), path(edge, "node", "id")))
	}

	return found
}

// searchFor is what a search finds once it finds all of want, or what it found when the index did not catch up within a
// few seconds: search-svc indexes changes a moment after they are made, those of each service on their own.
func searchFor(c *client, q string, want ...string) []string {
	c.t.Helper()

	var found []string

	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		found = searchOnce(c, q)
		if !slices.ContainsFunc(want, func(id string) bool { return !slices.Contains(found, id) }) {
			return found
		}
	}

	return found
}

// checkSearch checks the search query: author is named after word, and reader is another user.
func checkSearch(t *testing.T, word string, author *client, authorID, authorEmail string, reader *client) {
	t.Helper()

	published := author.ok(`mutation($title: String!) { createPost(data: { title: $title, body: "Found by search", published: true }) { post { id } } }`, map[string]any{"title": "Published " + word})
	postID := path(published, "createPost", "post", "id").(string)
	draft := author.ok(`mutation($title: String!) { createPost(data: { title: $title, body: "Not yet", published: false }) { post { id } } }`, map[string]any{"title": "Draft " + word})
	draftID := path(draft, "createPost", "post", "id").(string)
	comment := reader.ok(`mutation($post: ID!, $text: String!) { createComment(data: { post: $post, text: $text }) { comment { id } } }`, map[string]any{"post": postID, "text": "Agreed " + word})
	commentID := path(comment, "createComment", "comment", "id").(string)

	// Posts, comments and authors by name; another user's drafts never
	wanted := []string{"Post " + postID, "Comment " + commentID, "User " + authorID}
	found := strings.Join(searchFor(reader, word, wanted...), ", ")

	for _, want := range wanted {
		if !strings.Contains(found, want) {
			t.Fatalf("search: %s not found: %s", want, found)
		}
	}

	if strings.Contains(found, draftID) {
		t.Fatalf("another user found the draft: %s", found)
	}

	// A draft for its author
	if found := searchFor(author, word, "Post "+draftID); !strings.Contains(strings.Join(found, ", "), draftID) {
		t.Fatalf("the author did not find their draft: %v", found)
	}

	// Never a user by email
	data := reader.ok(search, map[string]any{"q": authorEmail, "types": []string{"user"}})
	if edges, _ := path(data, "search", "edges").([]any); len(edges) > 0 {
		t.Fatalf("found by email: %v", edges)
	}

	if res := reader.gql(search, map[string]any{"q": " "}); code(res) != "BAD_USER_INPUT" {
		t.Fatalf("empty query: %+v", res.Errors)
	}

	// A deleted post and its comments leave the index
	author.ok(`mutation($id: ID!) { deletePost(id: $id) { count } }`, map[string]any{"id": postID})

	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		if found := strings.Join(searchOnce(reader, word), ", "); !strings.Contains(found, postID) && !strings.Contains(found, commentID) {
			return
		}
	}

	t.Fatal("the deleted post or its comment is still found")
}
