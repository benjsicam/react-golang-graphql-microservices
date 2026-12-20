# Protocol Documentation
<a name="top"></a>

## Table of Contents

- [comment.proto](#comment-proto)
    - [Comment](#comment-Comment)
    - [CommentEdge](#comment-CommentEdge)
    - [CreateCommentInput](#comment-CreateCommentInput)
    - [FindCommentsBatchPayload](#comment-FindCommentsBatchPayload)
    - [FindCommentsPayload](#comment-FindCommentsPayload)
    - [PostVisibility](#comment-PostVisibility)
    - [UpdateCommentInput](#comment-UpdateCommentInput)
  
    - [CommentsService](#comment-CommentsService)
  
- [commons.proto](#commons-proto)
    - [BatchQuery](#commons-BatchQuery)
    - [Count](#commons-Count)
    - [Id](#commons-Id)
    - [PageInfo](#commons-PageInfo)
    - [Query](#commons-Query)
  
- [health.proto](#health-proto)
    - [HealthCheckRequest](#grpc-health-v1-HealthCheckRequest)
    - [HealthCheckResponse](#grpc-health-v1-HealthCheckResponse)
  
    - [HealthCheckResponse.ServingStatus](#grpc-health-v1-HealthCheckResponse-ServingStatus)
  
    - [Health](#grpc-health-v1-Health)
  
- [mailer.proto](#mailer-proto)
    - [SendMailInput](#mailer-SendMailInput)
    - [SendMailPayload](#mailer-SendMailPayload)
  
    - [MailerService](#mailer-MailerService)
  
- [post.proto](#post-proto)
    - [CreatePostInput](#post-CreatePostInput)
    - [FindPostsBatchPayload](#post-FindPostsBatchPayload)
    - [FindPostsPayload](#post-FindPostsPayload)
    - [Post](#post-Post)
    - [PostEdge](#post-PostEdge)
    - [UpdatePostInput](#post-UpdatePostInput)
  
    - [PostsService](#post-PostsService)
  
- [search.proto](#search-proto)
    - [AckChangesInput](#search-AckChangesInput)
    - [AckChangesPayload](#search-AckChangesPayload)
    - [Highlight](#search-Highlight)
    - [HighlightPart](#search-HighlightPart)
    - [ListChangesInput](#search-ListChangesInput)
    - [ListChangesPayload](#search-ListChangesPayload)
    - [QueueReindexInput](#search-QueueReindexInput)
    - [QueueReindexPayload](#search-QueueReindexPayload)
    - [SearchChange](#search-SearchChange)
    - [SearchDocument](#search-SearchDocument)
    - [SearchHit](#search-SearchHit)
    - [SearchInput](#search-SearchInput)
    - [SearchPayload](#search-SearchPayload)
  
    - [RecordType](#search-RecordType)
    - [SearchSort](#search-SearchSort)
  
    - [SearchFeedService](#search-SearchFeedService)
    - [SearchService](#search-SearchService)
  
- [user.proto](#user-proto)
    - [CreateUserInput](#user-CreateUserInput)
    - [FindUsersPayload](#user-FindUsersPayload)
    - [UpdateUserInput](#user-UpdateUserInput)
    - [User](#user-User)
    - [UserEdge](#user-UserEdge)
  
    - [UsersService](#user-UsersService)
  
- [Scalar Value Types](#scalar-value-types)



<a name="comment-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## comment.proto



<a name="comment-Comment"></a>

### Comment
Fields marked optional carry presence: a field that is not set (a NULL column, or a field an update leaves as
it is) is told apart from its zero value (false, 0, &#34;&#34;).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| text | [string](#string) | optional |  |
| author | [string](#string) | optional |  |
| post | [string](#string) | optional |  |
| createdAt | [string](#string) |  |  |
| updatedAt | [string](#string) |  |  |
| version | [int32](#int32) |  |  |
| postDraft | [bool](#bool) |  | Whether the comment&#39;s post is a draft: the comments of a draft are its author&#39;s alone to read. Named for the draft, not for publishing, so that a comment cached before the field existed reads as visible. |
| postAuthor | [string](#string) | optional | The author of the comment&#39;s post, who may read it while the post is a draft. |






<a name="comment-CommentEdge"></a>

### CommentEdge



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node | [Comment](#comment-Comment) |  |  |
| cursor | [string](#string) |  |  |






<a name="comment-CreateCommentInput"></a>

### CreateCommentInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| text | [string](#string) | optional |  |
| author | [string](#string) | optional |  |
| post | [string](#string) | optional |  |
| postDraft | [bool](#bool) | optional |  |
| postAuthor | [string](#string) | optional |  |






<a name="comment-FindCommentsBatchPayload"></a>

### FindCommentsBatchPayload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| results | [FindCommentsPayload](#comment-FindCommentsPayload) | repeated | One page per value of the BatchQuery, in the same order. |






<a name="comment-FindCommentsPayload"></a>

### FindCommentsPayload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| edges | [CommentEdge](#comment-CommentEdge) | repeated |  |
| pageInfo | [commons.PageInfo](#commons-PageInfo) |  |  |






<a name="comment-PostVisibility"></a>

### PostVisibility
Whether a post is a draft, and who wrote it, for every comment on it.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| post | [string](#string) |  |  |
| draft | [bool](#bool) |  |  |
| author | [string](#string) |  |  |






<a name="comment-UpdateCommentInput"></a>

### UpdateCommentInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| data | [Comment](#comment-Comment) |  |  |





 

 

 


<a name="comment-CommentsService"></a>

### CommentsService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| findMany | [.commons.Query](#commons-Query) | [FindCommentsPayload](#comment-FindCommentsPayload) | A lookup by ids only (where {&#34;id&#34;:{&#34;in&#34;:[...]}}) reads through the service&#39;s cache. |
| findManyBatch | [.commons.BatchQuery](#commons-BatchQuery) | [FindCommentsBatchPayload](#comment-FindCommentsBatchPayload) |  |
| findUnique | [.commons.Id](#commons-Id) | [Comment](#comment-Comment) | From the service&#39;s cache when it holds the comment. |
| findFirst | [.commons.Query](#commons-Query) | [Comment](#comment-Comment) |  |
| count | [.commons.Query](#commons-Query) | [.commons.Count](#commons-Count) |  |
| create | [CreateCommentInput](#comment-CreateCommentInput) | [Comment](#comment-Comment) |  |
| update | [UpdateCommentInput](#comment-UpdateCommentInput) | [Comment](#comment-Comment) |  |
| deleteMany | [.commons.Query](#commons-Query) | [.commons.Count](#commons-Count) |  |
| setPostVisibility | [PostVisibility](#comment-PostVisibility) | [.commons.Count](#commons-Count) | Hides the comments of a post that becomes a draft, or shows them again once it is published, in batches. Changes neither their version nor their updatedAt: the comments themselves have not changed. |

 



<a name="commons-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## commons.proto



<a name="commons-BatchQuery"></a>

### BatchQuery
A findMany per value, for DataLoader batches: `query` with its where ANDed with `field` equal to the value, so
that one call loads a page of related records for each of many parents (such as the posts of many authors).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| query | [Query](#commons-Query) |  |  |
| field | [string](#string) |  | The field that relates a record to its parent, e.g. &#34;author&#34;. |
| values | [string](#string) | repeated | At most 100 values. The results come in the same order. |






<a name="commons-Count"></a>

### Count



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| count | [int32](#int32) |  |  |






<a name="commons-Id"></a>

### Id



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |






<a name="commons-PageInfo"></a>

### PageInfo



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| startCursor | [string](#string) |  |  |
| endCursor | [string](#string) |  |  |
| hasNextPage | [bool](#bool) |  |  |
| hasPreviousPage | [bool](#bool) |  |  |






<a name="commons-Query"></a>

### Query
Prisma query arguments.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| select | [string](#string) | repeated | Fields to return, as in Prisma&#39;s `select`. All fields when empty. |
| where | [string](#string) |  | A JSON-encoded Prisma where input, e.g. {&#34;name&#34;:{&#34;contains&#34;:&#34;jane&#34;,&#34;mode&#34;:&#34;insensitive&#34;}}. |
| orderBy | [string](#string) |  | A JSON-encoded Prisma orderBy input, e.g. [{&#34;createdAt&#34;:&#34;desc&#34;}]. |
| take | [int32](#int32) |  | The page size for findMany. 25 when zero. |
| before | [string](#string) |  | Cursors from PageInfo, to page backward from `before` or forward from `after`. |
| after | [string](#string) |  |  |





 

 

 

 



<a name="health-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## health.proto



<a name="grpc-health-v1-HealthCheckRequest"></a>

### HealthCheckRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| service | [string](#string) |  |  |






<a name="grpc-health-v1-HealthCheckResponse"></a>

### HealthCheckResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| status | [HealthCheckResponse.ServingStatus](#grpc-health-v1-HealthCheckResponse-ServingStatus) |  |  |





 


<a name="grpc-health-v1-HealthCheckResponse-ServingStatus"></a>

### HealthCheckResponse.ServingStatus


| Name | Number | Description |
| ---- | ------ | ----------- |
| UNKNOWN | 0 |  |
| SERVING | 1 |  |
| NOT_SERVING | 2 |  |
| SERVICE_UNKNOWN | 3 |  |


 

 


<a name="grpc-health-v1-Health"></a>

### Health


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| Check | [HealthCheckRequest](#grpc-health-v1-HealthCheckRequest) | [HealthCheckResponse](#grpc-health-v1-HealthCheckResponse) |  |
| Watch | [HealthCheckRequest](#grpc-health-v1-HealthCheckRequest) | [HealthCheckResponse](#grpc-health-v1-HealthCheckResponse) stream |  |

 



<a name="mailer-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## mailer.proto



<a name="mailer-SendMailInput"></a>

### SendMailInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| template | [string](#string) |  |  |
| to | [string](#string) |  |  |
| data | [bytes](#bytes) |  |  |






<a name="mailer-SendMailPayload"></a>

### SendMailPayload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| isSent | [bool](#bool) |  |  |





 

 

 


<a name="mailer-MailerService"></a>

### MailerService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| send | [SendMailInput](#mailer-SendMailInput) | [SendMailPayload](#mailer-SendMailPayload) |  |

 



<a name="post-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## post.proto



<a name="post-CreatePostInput"></a>

### CreatePostInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| title | [string](#string) | optional |  |
| body | [string](#string) | optional |  |
| published | [bool](#bool) | optional |  |
| author | [string](#string) | optional |  |






<a name="post-FindPostsBatchPayload"></a>

### FindPostsBatchPayload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| results | [FindPostsPayload](#post-FindPostsPayload) | repeated | One page per value of the BatchQuery, in the same order. |






<a name="post-FindPostsPayload"></a>

### FindPostsPayload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| edges | [PostEdge](#post-PostEdge) | repeated |  |
| pageInfo | [commons.PageInfo](#commons-PageInfo) |  |  |






<a name="post-Post"></a>

### Post
Fields marked optional carry presence: a field that is not set (a NULL column, or a field an update leaves as
it is) is told apart from its zero value (false, 0, &#34;&#34;).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| title | [string](#string) | optional |  |
| body | [string](#string) | optional |  |
| published | [bool](#bool) | optional |  |
| author | [string](#string) | optional |  |
| createdAt | [string](#string) |  |  |
| updatedAt | [string](#string) |  |  |
| version | [int32](#int32) |  |  |






<a name="post-PostEdge"></a>

### PostEdge



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node | [Post](#post-Post) |  |  |
| cursor | [string](#string) |  |  |






<a name="post-UpdatePostInput"></a>

### UpdatePostInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| data | [Post](#post-Post) |  |  |





 

 

 


<a name="post-PostsService"></a>

### PostsService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| findMany | [.commons.Query](#commons-Query) | [FindPostsPayload](#post-FindPostsPayload) | A lookup by ids only (where {&#34;id&#34;:{&#34;in&#34;:[...]}}) reads through the service&#39;s cache. |
| findManyBatch | [.commons.BatchQuery](#commons-BatchQuery) | [FindPostsBatchPayload](#post-FindPostsBatchPayload) |  |
| findUnique | [.commons.Id](#commons-Id) | [Post](#post-Post) | From the service&#39;s cache when it holds the post. |
| findFirst | [.commons.Query](#commons-Query) | [Post](#post-Post) |  |
| count | [.commons.Query](#commons-Query) | [.commons.Count](#commons-Count) |  |
| create | [CreatePostInput](#post-CreatePostInput) | [Post](#post-Post) |  |
| update | [UpdatePostInput](#post-UpdatePostInput) | [Post](#post-Post) |  |
| deleteMany | [.commons.Query](#commons-Query) | [.commons.Count](#commons-Count) |  |

 



<a name="search-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## search.proto



<a name="search-AckChangesInput"></a>

### AckChangesInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| sequences | [int64](#int64) | repeated | The sequences of the changes indexed, at most 1000 |






<a name="search-AckChangesPayload"></a>

### AckChangesPayload







<a name="search-Highlight"></a>

### Highlight
A field of a result, around the parts that match the query.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| field | [string](#string) |  | title, name, body or text |
| parts | [HighlightPart](#search-HighlightPart) | repeated |  |






<a name="search-HighlightPart"></a>

### HighlightPart
A part of a highlighted field: the text between two matches, or a match.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| text | [string](#string) |  |  |
| match | [bool](#bool) |  |  |






<a name="search-ListChangesInput"></a>

### ListChangesInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| pageSize | [int32](#int32) |  | 1 to 1000; 100 when 0 |






<a name="search-ListChangesPayload"></a>

### ListChangesPayload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| changes | [SearchChange](#search-SearchChange) | repeated |  |






<a name="search-QueueReindexInput"></a>

### QueueReindexInput







<a name="search-QueueReindexPayload"></a>

### QueueReindexPayload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| lastSequence | [int64](#int64) |  | The sequence of the last change queued, 0 when there are no records |






<a name="search-SearchChange"></a>

### SearchChange
A change to a record that the search index has yet to take.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| sequence | [int64](#int64) |  | The change&#39;s place in the feed: changes are numbered in the order they were queued |
| id | [string](#string) |  | The id of the record that changed |
| document | [SearchDocument](#search-SearchDocument) |  | The record as it is now; absent when it no longer exists |






<a name="search-SearchDocument"></a>

### SearchDocument
A record as the search index keeps it: what can be searched, and who may find it. A user is found by name only:
never by email.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [RecordType](#search-RecordType) |  |  |
| id | [string](#string) |  |  |
| author | [string](#string) |  | Who wrote it (posts and comments) |
| post | [string](#string) |  | The post a comment is on |
| createdAt | [string](#string) |  | ISO 8601, in UTC |
| draft | [bool](#bool) |  | A draft (an unpublished post, or a comment on one) is found by its owner only |
| owner | [string](#string) |  | Who may find it while it is a draft: a post&#39;s author, or the author of a comment&#39;s post |
| title | [string](#string) |  |  |
| body | [string](#string) |  |  |
| text | [string](#string) |  | A comment&#39;s text |
| name | [string](#string) |  | A user&#39;s name |






<a name="search-SearchHit"></a>

### SearchHit



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [RecordType](#search-RecordType) |  |  |
| id | [string](#string) |  |  |
| score | [float](#float) |  | How well the record matches the query, whatever the sort: higher is better |
| highlights | [Highlight](#search-Highlight) | repeated |  |
| cursor | [string](#string) |  | The after of the results that follow this one |






<a name="search-SearchInput"></a>

### SearchInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| query | [string](#string) |  | 1 to 200 characters: words, &#34;a phrase&#34;, -word, either | or, prefix* |
| types | [RecordType](#search-RecordType) | repeated | The types to find; every type when empty |
| author | [string](#string) |  | Only what this user wrote |
| from | [string](#string) |  | Only what was created from this time (ISO 8601) on |
| to | [string](#string) |  | Only what was created before this time (ISO 8601) |
| sort | [SearchSort](#search-SearchSort) |  |  |
| first | [int32](#int32) |  | 1 to 50; 20 when 0 |
| after | [string](#string) |  | The cursor of the last result already read |
| viewer | [string](#string) |  | The user searching, who finds their own drafts and the comments on them; &#34;&#34; when signed out |






<a name="search-SearchPayload"></a>

### SearchPayload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| hits | [SearchHit](#search-SearchHit) | repeated |  |
| totalCount | [int64](#int64) |  | How many records the search finds, on every page |
| hasNextPage | [bool](#bool) |  |  |





 


<a name="search-RecordType"></a>

### RecordType
The kinds of records the search index holds.

| Name | Number | Description |
| ---- | ------ | ----------- |
| RECORD_TYPE_UNSPECIFIED | 0 |  |
| RECORD_TYPE_POST | 1 |  |
| RECORD_TYPE_COMMENT | 2 |  |
| RECORD_TYPE_USER | 3 |  |



<a name="search-SearchSort"></a>

### SearchSort
The orders of search results.

| Name | Number | Description |
| ---- | ------ | ----------- |
| SEARCH_SORT_RELEVANCE | 0 | Best match first, then newest first |
| SEARCH_SORT_NEWEST | 1 |  |


 

 


<a name="search-SearchFeedService"></a>

### SearchFeedService
The changes to a service&#39;s searchable records, which users-svc, posts-svc and comments-svc queue in their own
database, in the transaction of each change, for search-svc to index.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| listChanges | [ListChangesInput](#search-ListChangesInput) | [ListChangesPayload](#search-ListChangesPayload) | The oldest changes not yet acknowledged, each with its record as it is now. |
| ackChanges | [AckChangesInput](#search-AckChangesInput) | [AckChangesPayload](#search-AckChangesPayload) | Takes indexed changes off the feed, by sequence. |
| queueReindex | [QueueReindexInput](#search-QueueReindexInput) | [QueueReindexPayload](#search-QueueReindexPayload) | Queues a change for every record, to fill a new index. |


<a name="search-SearchService"></a>

### SearchService
Searches the posts, comments and users (by name) that the viewer may see.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| search | [SearchInput](#search-SearchInput) | [SearchPayload](#search-SearchPayload) |  |

 



<a name="user-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## user.proto



<a name="user-CreateUserInput"></a>

### CreateUserInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) | optional |  |
| email | [string](#string) | optional |  |
| password | [string](#string) | optional |  |
| age | [int32](#int32) | optional |  |






<a name="user-FindUsersPayload"></a>

### FindUsersPayload



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| edges | [UserEdge](#user-UserEdge) | repeated |  |
| pageInfo | [commons.PageInfo](#commons-PageInfo) |  |  |






<a name="user-UpdateUserInput"></a>

### UpdateUserInput



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| data | [User](#user-User) |  |  |






<a name="user-User"></a>

### User
Fields marked optional carry presence: a field that is not set (a NULL column, or a field an update leaves as
it is) is told apart from its zero value (false, 0, &#34;&#34;).


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  |  |
| name | [string](#string) | optional |  |
| email | [string](#string) | optional |  |
| password | [string](#string) | optional |  |
| age | [int32](#int32) | optional |  |
| createdAt | [string](#string) |  |  |
| updatedAt | [string](#string) |  |  |
| version | [int32](#int32) |  |  |






<a name="user-UserEdge"></a>

### UserEdge



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| node | [User](#user-User) |  |  |
| cursor | [string](#string) |  |  |





 

 

 


<a name="user-UsersService"></a>

### UsersService


| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| findMany | [.commons.Query](#commons-Query) | [FindUsersPayload](#user-FindUsersPayload) | Without the password hash, unless select asks for it. A lookup by ids only (where {&#34;id&#34;:{&#34;in&#34;:[...]}}) reads through the cache. |
| findUnique | [.commons.Id](#commons-Id) | [User](#user-User) | From the service&#39;s cache when it holds the user. Without the password hash: findFirst returns it. |
| findFirst | [.commons.Query](#commons-Query) | [User](#user-User) |  |
| count | [.commons.Query](#commons-Query) | [.commons.Count](#commons-Count) |  |
| create | [CreateUserInput](#user-CreateUserInput) | [User](#user-User) |  |
| update | [UpdateUserInput](#user-UpdateUserInput) | [User](#user-User) |  |
| deleteMany | [.commons.Query](#commons-Query) | [.commons.Count](#commons-Count) |  |

 



## Scalar Value Types

| .proto Type | Notes | C++ | Java | Python | Go | C# | PHP | Ruby |
| ----------- | ----- | --- | ---- | ------ | -- | -- | --- | ---- |
| <a name="double" /> double |  | double | double | float | float64 | double | float | Float |
| <a name="float" /> float |  | float | float | float | float32 | float | float | Float |
| <a name="int32" /> int32 | Uses variable-length encoding. Inefficient for encoding negative numbers – if your field is likely to have negative values, use sint32 instead. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="int64" /> int64 | Uses variable-length encoding. Inefficient for encoding negative numbers – if your field is likely to have negative values, use sint64 instead. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="uint32" /> uint32 | Uses variable-length encoding. | uint32 | int | int/long | uint32 | uint | integer | Bignum or Fixnum (as required) |
| <a name="uint64" /> uint64 | Uses variable-length encoding. | uint64 | long | int/long | uint64 | ulong | integer/string | Bignum or Fixnum (as required) |
| <a name="sint32" /> sint32 | Uses variable-length encoding. Signed int value. These more efficiently encode negative numbers than regular int32s. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="sint64" /> sint64 | Uses variable-length encoding. Signed int value. These more efficiently encode negative numbers than regular int64s. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="fixed32" /> fixed32 | Always four bytes. More efficient than uint32 if values are often greater than 2^28. | uint32 | int | int | uint32 | uint | integer | Bignum or Fixnum (as required) |
| <a name="fixed64" /> fixed64 | Always eight bytes. More efficient than uint64 if values are often greater than 2^56. | uint64 | long | int/long | uint64 | ulong | integer/string | Bignum |
| <a name="sfixed32" /> sfixed32 | Always four bytes. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="sfixed64" /> sfixed64 | Always eight bytes. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="bool" /> bool |  | bool | boolean | boolean | bool | bool | boolean | TrueClass/FalseClass |
| <a name="string" /> string | A string must always contain UTF-8 encoded or 7-bit ASCII text. | string | String | str/unicode | string | string | string | String (UTF-8) |
| <a name="bytes" /> bytes | May contain any arbitrary sequence of bytes. | string | ByteString | str | []byte | ByteString | string | String (ASCII-8BIT) |

