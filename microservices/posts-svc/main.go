// posts-svc owns the posts: a gRPC service over its own PostgreSQL database, with a read cache of posts by id in
// Redis.
package main

import (
	"embed"

	"google.golang.org/grpc"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/postpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/searchfeed"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/service"
)

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	service.Main(service.Definition{
		Name:          "posts-svc",
		GRPCService:   postpb.PostsService_ServiceDesc.ServiceName,
		Migrations:    migrations,
		MigrationsDir: "migrations",
		Register: func(server *grpc.Server, deps service.Dependencies) {
			records := NewStore(deps)
			postpb.RegisterPostsServiceServer(server, NewServer(records))
			searchpb.RegisterSearchFeedServiceServer(server, searchfeed.NewServer(searchfeed.Source{
				DB: deps.DB, Schema: deps.Schema, Table: "posts", Store: records, Document: SearchDocument,
			}))
		},
	})
}
