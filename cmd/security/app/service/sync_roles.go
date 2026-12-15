package service

import (
	"context"
	"slices"

	"github.com/Zapharaos/fihub-backend/cmd/security/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// SyncUserRoles sets the roles granted by an identity provider (SSO login). Internal: no permission check, the
// caller is the API after a verified login. Only the managed roles change, roles assigned by hand are kept.
func (s *Service) SyncUserRoles(_ context.Context, req *securitypb.SyncUserRolesRequest) (*securitypb.SyncUserRolesResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "Invalid user ID")
	}

	current, err := repositories.R().R().ListByUserId(userID)
	if err != nil {
		zap.L().Error("SyncUserRoles.ListByUserId", zap.Error(err))
		return nil, status.Error(codes.Internal, "Failed to list user roles")
	}

	// Keep the roles the provider does not manage
	roleIDs := []uuid.UUID{}
	for _, role := range current {
		if !slices.Contains(req.GetManagedRoles(), role.Name) {
			roleIDs = append(roleIDs, role.Id)
		}
	}

	// Add the granted ones (a managed role missing in the database is skipped: create it from the admin panel)
	for _, name := range req.GetGrantedRoles() {
		if !slices.Contains(req.GetManagedRoles(), name) {
			continue
		}
		role, found, err := repositories.R().R().GetByName(name)
		if err != nil {
			zap.L().Error("SyncUserRoles.GetByName", zap.Error(err))
			return nil, status.Error(codes.Internal, "Failed to get role")
		}
		if !found {
			zap.L().Warn("SyncUserRoles: unknown role", zap.String("role", name))
			continue
		}
		if !slices.Contains(roleIDs, role.Id) {
			roleIDs = append(roleIDs, role.Id)
		}
	}

	if err := repositories.R().R().SetForUser(userID, roleIDs); err != nil {
		zap.L().Error("SyncUserRoles.SetForUser", zap.Error(err))
		return nil, status.Error(codes.Internal, "Failed to set user roles")
	}
	return &securitypb.SyncUserRolesResponse{}, nil
}
