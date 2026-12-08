package clients

import (
	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/gen/go/healthpb"
	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/gen/go/pricingpb"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
)

type Clients struct {
	health       healthpb.HealthServiceClient
	user         userpb.UserServiceClient
	auth         authpb.AuthServiceClient
	security     securitypb.SecurityServiceClient
	broker       brokerpb.BrokerServiceClient
	transaction  transactionpb.TransactionServiceClient
	notification notificationpb.NotificationServiceClient
	sync         syncpb.SyncServiceClient
	audit        auditpb.AuditServiceClient
	pricing      pricingpb.PricingServiceClient
	portfolio    portfoliopb.PortfolioServiceClient
}

type ClientOption func(*Clients)

func WithHealthClient(health healthpb.HealthServiceClient) ClientOption {
	return func(c *Clients) { c.health = health }
}

func WithUserClient(user userpb.UserServiceClient) ClientOption {
	return func(c *Clients) { c.user = user }
}

func WithAuthClient(auth authpb.AuthServiceClient) ClientOption {
	return func(c *Clients) { c.auth = auth }
}

func WithSecurityClient(security securitypb.SecurityServiceClient) ClientOption {
	return func(c *Clients) { c.security = security }
}

func WithBrokerClient(broker brokerpb.BrokerServiceClient) ClientOption {
	return func(c *Clients) { c.broker = broker }
}

func WithTransactionClient(transaction transactionpb.TransactionServiceClient) ClientOption {
	return func(c *Clients) { c.transaction = transaction }
}

func WithSyncClient(sync syncpb.SyncServiceClient) ClientOption {
	return func(c *Clients) { c.sync = sync }
}

func WithNotificationClient(notification notificationpb.NotificationServiceClient) ClientOption {
	return func(c *Clients) { c.notification = notification }
}

func NewClients(opts ...ClientOption) Clients {
	var c Clients
	for _, opt := range opts {
		opt(&c)
	}
	return c
}

func (c Clients) Health() healthpb.HealthServiceClient {
	return c.health
}

func (c Clients) User() userpb.UserServiceClient {
	return c.user
}

func (c Clients) Auth() authpb.AuthServiceClient {
	return c.auth
}

func (c Clients) Security() securitypb.SecurityServiceClient {
	return c.security
}

func (c Clients) Broker() brokerpb.BrokerServiceClient {
	return c.broker
}

func (c Clients) Transaction() transactionpb.TransactionServiceClient {
	return c.transaction
}

func (c Clients) Sync() syncpb.SyncServiceClient {
	return c.sync
}

func (c Clients) Notification() notificationpb.NotificationServiceClient {
	return c.notification
}

var _globalClients Clients

// C is used to access the global clients singleton
func C() Clients {
	return _globalClients
}

// ReplaceGlobals affect a new clients to the global clients singleton
func ReplaceGlobals(clients Clients) func() {
	prev := _globalClients
	_globalClients = clients
	return func() { ReplaceGlobals(prev) }
}

func WithAuditClient(audit auditpb.AuditServiceClient) ClientOption {
	return func(c *Clients) { c.audit = audit }
}

func (c Clients) Audit() auditpb.AuditServiceClient {
	return c.audit
}

func WithPricingClient(pricing pricingpb.PricingServiceClient) ClientOption {
	return func(c *Clients) { c.pricing = pricing }
}

func (c Clients) Pricing() pricingpb.PricingServiceClient {
	return c.pricing
}

func WithPortfolioClient(portfolio portfoliopb.PortfolioServiceClient) ClientOption {
	return func(c *Clients) { c.portfolio = portfolio }
}

func (c Clients) Portfolio() portfoliopb.PortfolioServiceClient {
	return c.portfolio
}
