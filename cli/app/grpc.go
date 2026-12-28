package app

import (
	"os"
	"path/filepath"
)

// grpcServerFile is the gRPC server of a project created with --with-grpc.
const grpcServerFile = "internal/framework/server/grpc.go"

// GrpcFolders are the folders of a project created with --with-grpc: the
// contracts (.proto) and the Go code made from them, with the server and
// client adapters of the usecases and the interceptors (the gRPC
// counterparts of the handlers and the middlewares).
var GrpcFolders = ProjectFolders{
	"proto",
	"internal/framework/grpc/servers",
	"internal/framework/grpc/clients",
	"internal/framework/grpc/interceptors",
}

// WithGRPC makes the new project serve and call gRPC: it gets the gRPC
// server, the clients of the services it calls, their settings in .env and a
// "make proto" target. Without it, the project has no gRPC code or dependency.
func WithGRPC() NewAppOption {
	return func(o *newAppOptions) { o.grpc = true }
}

// usesGRPC tells whether the project uses gRPC: as given to NewApp, or, for a
// project created by an earlier command, whether it has the gRPC server.
func (cli *ShipwaveCli) usesGRPC() bool {
	if cli.grpc != nil {
		return *cli.grpc
	}

	_, err := os.Stat(filepath.Join(cli.RootPath, grpcServerFile))
	uses := err == nil
	cli.grpc = &uses
	return uses
}

// projectFolders are the folders NewApp creates.
func projectFolders(grpc, messaging bool) ProjectFolders {
	folders := append(ProjectFolders{}, Folders...)
	if grpc {
		folders = append(folders, GrpcFolders...)
	}
	if messaging {
		folders = append(folders, MessagingFolders...)
	}
	return folders
}
