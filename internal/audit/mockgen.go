package audit

//go:generate mockgen -source=repository.go -destination=../../test/mocks/audit_repository.go --package=mocks -mock_names=Repository=AuditRepository Repository
