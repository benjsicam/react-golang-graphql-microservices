// users-svc owns the users and their authentication data: a gRPC service over its own PostgreSQL database, with a
// read cache of users by id in Redis.
package main

import (
	"embed"

	"google.golang.org/grpc"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/userpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/searchfeed"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/service"
)

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	service.Main(service.Definition{
		Name:          "users-svc",
		GRPCService:   userpb.UsersService_ServiceDesc.ServiceName,
		Migrations:    migrations,
		MigrationsDir: "migrations",
		Register: func(server *grpc.Server, deps service.Dependencies) {
			records := NewStore(deps)
			userpb.RegisterUsersServiceServer(server, NewServer(records))
			searchpb.RegisterSearchFeedServiceServer(server, searchfeed.NewServer(searchfeed.Source{
				DB: deps.DB, Schema: deps.Schema, Table: "users", Store: records, Document: SearchDocument,
			}))
		},
	})
}
