// Package boot wires the security service, both as a microservice and inside the monolith.
package boot

import (
	"github.com/Zapharaos/fihub-backend/cmd/security/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/security/app/service"
	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/internal/audit"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"google.golang.org/grpc"
)

// ServiceName is the name of the security service (configuration keys, health checks).
const ServiceName = "SECURITY"

// Register registers the security and audit gRPC services on s and returns the public security service,
// used as the in-process security facade.
func Register(s *grpc.Server) *service.PublicService {
	publicService := &service.PublicService{}
	securitypb.RegisterPublicSecurityServiceServer(s, publicService)
	securitypb.RegisterSecurityServiceServer(s, &service.Service{})
	auditpb.RegisterAuditServiceServer(s, &service.AuditService{})
	return publicService
}

// SetupPostgresRepositories initializes the Postgres repositories of the service.
func SetupPostgresRepositories() {
	roleRepository := repositories.NewRolePostgresRepository(database.DB().Postgres().DB)
	permissionRepository := repositories.NewPermissionPostgresRepository(database.DB().Postgres().DB)
	repositories.ReplaceGlobals(repositories.NewRepository(roleRepository, permissionRepository))
	audit.ReplaceGlobals(audit.NewPostgresRepository(database.DB().Postgres().DB))
}

// IsHealthy indicates whether the service is healthy.
func IsHealthy() bool {
	return database.DB().Postgres().IsHealthy()
}
