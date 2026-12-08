package notifications

//go:generate mockgen -source=repository.go -destination=../../test/mocks/notification_repository.go --package=mocks -mock_names=Repository=NotificationRepository Repository
