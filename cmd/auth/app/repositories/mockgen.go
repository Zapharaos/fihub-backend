package repositories

//go:generate mockgen -source=repository.go -destination=../../../../test/mocks/auth_repository.go --package=mocks -mock_names=Repository=AuthRepository Repository
