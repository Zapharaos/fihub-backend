package router

import (
	"github.com/Zapharaos/fihub-backend/cmd/api/app/audit"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/middleware"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/server"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/go-chi/chi/v5"
	mw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/go-chi/httprate"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"net"
	"net/http"
	"strings"
	"time"
)

// maxRequestBodySize limits the size of incoming request bodies (broker images included).
// File imports (10 MiB files) get the multipart envelope allowance on top of it.
const maxRequestBodySize = 10 << 20 // 10 MiB

// importRequestBodySize is the request body limit of POST /import/preview
const importRequestBodySize = maxRequestBodySize + 1<<20

// securityHeaders sets HTTP security headers on every response.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// clientIPKey keys rate limiting off the client IP resolved by the ClientIPFrom* middleware.
func clientIPKey(r *http.Request) (string, error) {
	if ip := mw.GetClientIP(r.Context()); ip != "" {
		return ip, nil
	}
	// Fallback: TCP peer address (not spoofable)
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr, nil
	}
	return host, nil
}

// limitByClientIP rate limits requests per resolved client IP.
func limitByClientIP(requestLimit int, windowLength time.Duration) func(http.Handler) http.Handler {
	return httprate.LimitBy(requestLimit, windowLength, clientIPKey)
}

// twoFactorRateLimit returns the rate limit of the two-factor settings endpoints (default 10 requests per 15 minutes)
func twoFactorRateLimit() (int, time.Duration) {
	limit := viper.GetInt("TWO_FACTOR_RATE_LIMIT")
	if limit == 0 {
		limit = 10
	}
	window := viper.GetDuration("TWO_FACTOR_RATE_WINDOW")
	if window == 0 {
		window = 15 * time.Minute
	}
	return limit, window
}

// limitByUser rate limits requests per authenticated user (per client IP when there is none)
func limitByUser(requestLimit int, windowLength time.Duration) func(http.Handler) http.Handler {
	return httprate.LimitBy(requestLimit, windowLength, func(r *http.Request) (string, error) {
		if userID, ok := handlers.U().GetUserIDFromContext(r); ok {
			return "user:" + userID, nil
		}
		return clientIPKey(r)
	})
}

// limitByCodeSource rate limits the verification code endpoints of a logged-in user (password and email change)
// according to where the code comes from:
//   - two-factor authentication enabled: the code comes from the authenticator app, nothing is sent, so the per user
//     limit of the two-factor endpoints applies (TWO_FACTOR_RATE_LIMIT per TWO_FACTOR_RATE_WINDOW);
//   - otherwise: an email is sent, so the stricter per IP limit of the email codes applies (emailLimiter).
//
// When the status cannot be read, the email limit applies (the stricter one).
func limitByCodeSource(emailLimiter func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	authenticatorLimiter := limitByUser(twoFactorRateLimit())
	return func(next http.Handler) http.Handler {
		viaEmail := emailLimiter(next)
		viaAuthenticator := authenticatorLimiter(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if twoFactorEnabled(r) {
				viaAuthenticator.ServeHTTP(w, r)
				return
			}
			viaEmail.ServeHTTP(w, r)
		})
	}
}

// twoFactorEnabled reports whether the logged-in user has two-factor authentication enabled
func twoFactorEnabled(r *http.Request) bool {
	userID, ok := handlers.U().GetUserIDFromContext(r)
	if !ok || userID == "" {
		return false
	}
	response, err := clients.C().Auth().GetTwoFactorStatus(r.Context(), &authpb.GetTwoFactorStatusRequest{UserId: userID})
	if err != nil {
		zap.L().Warn("rate limit: cannot read the two-factor status, applying the email limit", zap.Error(err))
		return false
	}
	return response.GetEnabled()
}

// bankRateLimit returns the rate limit of the bank routes (BANK_RATE_LIMIT per BANK_RATE_WINDOW, 10 per minute by default)
func bankRateLimit() (int, time.Duration) {
	limit := viper.GetInt("BANK_RATE_LIMIT")
	if limit == 0 {
		limit = 10
	}
	window := viper.GetDuration("BANK_RATE_WINDOW")
	if window == 0 {
		window = time.Minute
	}
	return limit, window
}

// requestSize limits the request body size (larger for file imports)
func requestSize(next http.Handler) http.Handler {
	defaultLimit := mw.RequestSize(maxRequestBodySize)(next)
	importLimit := mw.RequestSize(importRequestBodySize)(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/"), "/import/preview") {
			importLimit.ServeHTTP(w, r)
			return
		}
		defaultLimit.ServeHTTP(w, r)
	})
}

// New Sets up the api's router
func New(config server.Config) *chi.Mux {

	// Create router
	r := chi.NewRouter()

	// Setup router
	r.Use(mw.RequestID)
	// Resolve the client IP with an explicit trust model: X-Forwarded-For is only honoured for the
	// configured number of trusted proxies, otherwise the TCP remote address is used (not spoofable).
	if config.TrustedProxies > 0 {
		r.Use(mw.ClientIPFromXFFTrustedProxies(config.TrustedProxies))
	} else {
		r.Use(mw.ClientIPFromRemoteAddr)
	}
	r.Use(mw.Logger)
	r.Use(mw.Recoverer)
	r.Use(securityHeaders)
	r.Use(requestSize)

	// CORS
	if config.CORS {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   strings.Split(config.AllowOrigin, ","),
			AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token", "X-Requested-With"},
			ExposedHeaders:   []string{"Link", "Content-Disposition", "X-Export-Truncated", "X-Deleted-Transactions"},
			AllowCredentials: true, // required by the HttpOnly authentication cookie
			MaxAge:           300,  // Maximum value not ignored by any of major browsers
		}))
	}

	// Set a timeout value on the request context (ctx), that will signal
	// through ctx.Done() that the request has timed out and further
	// processing should be stopped.
	r.Use(mw.Timeout(60 * time.Second))

	// Setup handler utils
	handlers.ReplaceGlobals(handlers.NewUtils())

	// Declare routes
	// Probes for orchestrators, outside of the API base path
	r.Get("/healthz", handlers.LivenessHandler)
	r.Get("/readyz", handlers.ReadinessHandler)

	apiBasePath := viper.GetString("API_BASE_PATH")
	r.Route(apiBasePath, func(r chi.Router) {

		// Health
		r.Get("/health", handlers.HealthCheckHandler)

		// Bank callback: public redirect target of the banks (the single use state identifies the user), rate limited per IP
		r.With(limitByClientIP(bankRateLimit())).Get("/bank/callback", handlers.BankCallback)

		// Authentication
		r.Route("/auth", func(r chi.Router) {

			// Token : rate limited to mitigate credentials brute force
			loginRateLimit := viper.GetInt("LOGIN_RATE_LIMIT")
			if loginRateLimit == 0 {
				loginRateLimit = 10
			}
			loginRateWindow := viper.GetDuration("LOGIN_RATE_WINDOW")
			if loginRateWindow == 0 {
				loginRateWindow = 1 * time.Minute
			}
			r.With(limitByClientIP(loginRateLimit, loginRateWindow)).Post("/token", handlers.GetToken)
			// Second factor of a login (two-factor authentication enabled): same per IP limit as the password step
			r.With(limitByClientIP(loginRateLimit, loginRateWindow)).Post("/token/2fa", handlers.VerifyTwoFactorLogin)
			r.With(audit.Middleware).Post("/logout", handlers.Logout)

			// Public settings of the login page, and single sign-on (OpenID Connect), rate limited like the login
			r.Get("/config", handlers.AuthConfig)
			r.With(limitByClientIP(loginRateLimit, loginRateWindow)).Get("/oidc/login", handlers.OIDCLogin)
			r.With(limitByClientIP(loginRateLimit, loginRateWindow)).Get("/oidc/callback", handlers.OIDCCallback)

			// User registration
			r.Route("/register", func(r chi.Router) {

				// Retrieve config values for OTP request : rate limiting
				otpRequestRateLimit := viper.GetInt("OTP_REQUEST_RATE_LIMIT")
				otpRequestRateWindow := viper.GetDuration("OTP_REQUEST_RATE_WINDOW")
				if otpRequestRateWindow == 0 {
					otpRequestRateWindow = 24 * time.Hour
				}

				// Retrieve config values for OTP input : attempts limiting
				otpInputAttemptLimit := viper.GetInt("OTP_INPUT_ATTEMPT_LIMIT")
				otpInputAttemptWindow := viper.GetDuration("OTP_INPUT_ATTEMPT_WINDOW")
				if otpInputAttemptWindow == 0 {
					otpInputAttemptWindow = 1 * time.Hour
				}

				r.With(limitByClientIP(otpRequestRateLimit, otpRequestRateWindow)).Post("/otp", handlers.GenerateSignupOTP)
				r.With(limitByClientIP(otpInputAttemptLimit, otpInputAttemptWindow)).Post("/otp/validate", handlers.ValidateSignupOTP)
				r.With(audit.Middleware).Post("/", handlers.RegisterUser)
			})

			// Password routes
			r.Route("/password", func(r chi.Router) {

				// Forgot password flow
				r.Route("/reset", func(r chi.Router) {

					// Retrieve config values for OTP request : rate limiting
					otpRequestRateLimit := viper.GetInt("OTP_REQUEST_RATE_LIMIT")
					otpRequestRateWindow := viper.GetDuration("OTP_REQUEST_RATE_WINDOW")
					if otpRequestRateWindow == 0 {
						otpRequestRateWindow = 24 * time.Hour
					}

					// Retrieve config values for OTP input : attempts limiting
					otpInputAttemptLimit := viper.GetInt("OTP_INPUT_ATTEMPT_LIMIT")
					otpInputAttemptWindow := viper.GetDuration("OTP_INPUT_ATTEMPT_WINDOW")
					if otpInputAttemptWindow == 0 {
						otpInputAttemptWindow = 1 * time.Hour
					}

					r.With(limitByClientIP(otpRequestRateLimit, otpRequestRateWindow)).Post("/otp", handlers.GenerateForgottenPasswordOTP)
					r.With(limitByClientIP(otpInputAttemptLimit, otpInputAttemptWindow)).Post("/otp/validate", handlers.ValidateForgottenPasswordOTP)
					// Second factor when two-factor authentication is enabled (also limited per user by the auth service)
					r.With(limitByClientIP(otpInputAttemptLimit, otpInputAttemptWindow)).Post("/otp/2fa", handlers.VerifyPasswordResetTwoFactor)
					r.With(audit.Middleware).Put("/", handlers.ResetForgottenPassword)
				})
			})
		})

		// Protected routes
		r.Group(buildProtectedRoutes(config))
	})

	// Return router
	return r
}

func buildProtectedRoutes(config server.Config) func(r chi.Router) {
	return func(r chi.Router) {

		// Apply auth middleware to protected routes
		r.Use(middleware.AuthMiddleware(config))

		// Record the meaningful actions in the audit trail
		r.Use(audit.Middleware)

		// Users
		r.Route("/user", func(r chi.Router) {

			// User's self profile : retrieving userID through context
			r.Route("/me", func(r chi.Router) {
				r.Get("/", handlers.GetUserSelf)
				r.Put("/", handlers.UpdateUserSelf)
				r.Delete("/", handlers.DeleteUserSelf)
				r.Put("/preferences", handlers.UpdateUserPreferences)

				// Profile picture
				r.Route("/avatar", func(r chi.Router) {
					r.Get("/", handlers.GetUserAvatar)
					r.Post("/", handlers.UploadUserAvatar)
					r.Delete("/", handlers.DeleteUserAvatar)
				})

				// Login sessions
				r.Route("/sessions", func(r chi.Router) {
					r.Get("/", handlers.ListSessions)
					r.Delete("/", handlers.RevokeOtherSessions)
					r.Delete("/{id}", handlers.RevokeSession)
				})

				// Two-factor authentication (TOTP): codes are rate limited per user against brute force
				r.Route("/2fa", func(r chi.Router) {
					r.Get("/", handlers.GetTwoFactorStatus)
					// One limiter shared by every code-checking endpoint (TWO_FACTOR_RATE_LIMIT per TWO_FACTOR_RATE_WINDOW)
					limitCodes := limitByUser(twoFactorRateLimit())
					r.With(limitCodes).Post("/setup", handlers.BeginTwoFactorSetup)
					r.With(limitCodes).Post("/setup/confirm", handlers.ConfirmTwoFactorSetup)
					r.With(limitCodes).Post("/disable", handlers.DisableTwoFactor)
					r.With(limitCodes).Post("/recovery-codes", handlers.RegenerateRecoveryCodes)
				})

				// Personal access tokens (MCP)
				r.Route("/mcp/tokens", func(r chi.Router) {
					r.Get("/", handlers.ListMCPTokens)
					r.Post("/", handlers.CreateMCPToken)
					r.Delete("/{id}", handlers.RevokeMCPToken)
				})

				// Logged-in user changing password (security verification)
				r.Route("/password", func(r chi.Router) {

					// Retrieve config values for OTP request : rate limiting
					otpRequestRateLimit := viper.GetInt("OTP_REQUEST_RATE_LIMIT")
					otpRequestRateWindow := viper.GetDuration("OTP_REQUEST_RATE_WINDOW")
					if otpRequestRateWindow == 0 {
						otpRequestRateWindow = 24 * time.Hour
					}

					// Retrieve config values for OTP input : attempts limiting
					otpInputAttemptLimit := viper.GetInt("OTP_INPUT_ATTEMPT_LIMIT")
					otpInputAttemptWindow := viper.GetDuration("OTP_INPUT_ATTEMPT_WINDOW")
					if otpInputAttemptWindow == 0 {
						otpInputAttemptWindow = 1 * time.Hour
					}

					// No email is sent when two-factor authentication is enabled: see limitByCodeSource
					r.With(limitByCodeSource(limitByClientIP(otpRequestRateLimit, otpRequestRateWindow))).Post("/otp", handlers.GenerateChangePasswordOTP)
					r.With(limitByCodeSource(limitByClientIP(otpInputAttemptLimit, otpInputAttemptWindow))).Post("/otp/validate", handlers.ValidateChangePasswordOTP)
					r.Put("/", handlers.SubmitChangePassword)
				})

				// Logged-in user changing email: identity check, then a code sent to the new address
				r.Route("/email", func(r chi.Router) {
					otpRequestRateLimit := viper.GetInt("OTP_REQUEST_RATE_LIMIT")
					otpRequestRateWindow := viper.GetDuration("OTP_REQUEST_RATE_WINDOW")
					if otpRequestRateWindow == 0 {
						otpRequestRateWindow = 24 * time.Hour
					}
					otpInputAttemptLimit := viper.GetInt("OTP_INPUT_ATTEMPT_LIMIT")
					otpInputAttemptWindow := viper.GetDuration("OTP_INPUT_ATTEMPT_WINDOW")
					if otpInputAttemptWindow == 0 {
						otpInputAttemptWindow = 1 * time.Hour
					}

					// Identity check: no email is sent when two-factor authentication is enabled (see limitByCodeSource)
					r.With(limitByCodeSource(limitByClientIP(otpRequestRateLimit, otpRequestRateWindow))).Post("/otp", handlers.GenerateEmailChangeOTP)
					r.With(limitByCodeSource(limitByClientIP(otpInputAttemptLimit, otpInputAttemptWindow))).Post("/otp/validate", handlers.ValidateEmailChangeOTP)
					// Always sends an email (to the new address)
					r.With(limitByClientIP(otpRequestRateLimit, otpRequestRateWindow)).Post("/request", handlers.RequestEmailChange)
					r.With(limitByClientIP(otpInputAttemptLimit, otpInputAttemptWindow)).Put("/", handlers.ConfirmEmailChange)
				})
			})

			// User specific
			r.Route("/{id}", func(r chi.Router) {
				r.Get("/", handlers.GetUser)
				r.Delete("/", handlers.DeleteUser)
			})
		})

		// Security
		r.Route("/security", func(r chi.Router) {

			// Permission
			r.Route("/permission", func(r chi.Router) {
				r.Post("/", handlers.CreatePermission)
				r.Get("/", handlers.ListPermissions)

				// Permission specific
				r.Route("/{id}", func(r chi.Router) {
					r.Get("/", handlers.GetPermission)
					r.Put("/", handlers.UpdatePermission)
					r.Delete("/", handlers.DeletePermission)
				})
			})

			// Role
			r.Route("/role", func(r chi.Router) {
				r.Post("/", handlers.CreateRole)
				r.Get("/", handlers.ListRoles)

				// Role specific
				r.Route("/{id}", func(r chi.Router) {
					r.Get("/", handlers.GetRole)
					r.Put("/", handlers.UpdateRole)
					r.Delete("/", handlers.DeleteRole)

					// Permissions
					r.Route("/permission", func(r chi.Router) {
						r.Get("/", handlers.GetRolePermissions)
						r.Put("/", handlers.SetRolePermissions)
					})

					// Users
					r.Route("/user", func(r chi.Router) {
						r.Get("/", handlers.ListUsersForRole)
						r.Put("/", handlers.AddUsersToRole)
						r.Delete("/", handlers.RemoveUsersFromRole)
					})
				})

				// User roles specific
				r.Route("/user", func(r chi.Router) {
					r.Get("/", handlers.ListUsersWithRoles)

					r.Route("/{id}", func(r chi.Router) {
						r.Get("/", handlers.ListRolesWithPermissionsForUser)
						r.Put("/", handlers.SetRolesForUser)
					})
				})
			})
		})

		// Broker
		r.Route("/broker", func(r chi.Router) {
			r.Post("/", handlers.CreateBroker)
			r.Get("/", handlers.ListBrokers)

			// Broker specific
			r.Route("/{id}", func(r chi.Router) {
				r.Get("/", handlers.GetBroker)
				r.Put("/", handlers.UpdateBroker)
				r.Delete("/", handlers.DeleteBroker)

				// Image
				r.Route("/image", func(r chi.Router) {
					r.Post("/", handlers.CreateBrokerImage)

					r.Route("/{image_id}", func(r chi.Router) {
						r.Get("/", handlers.GetBrokerImage)
						r.Put("/", handlers.UpdateBrokerImage)
						r.Delete("/", handlers.DeleteBrokerImage)
					})
				})

				// User specific : retrieving userID through context
				r.Delete("/user", handlers.DeleteUserBroker)
			})

			// Broker user specific : retrieving userID through context
			r.Route("/user", func(r chi.Router) {
				r.Post("/", handlers.CreateUserBroker)
				r.Get("/", handlers.ListUserBrokers)
			})
		})

		// Transaction : retrieving userID through context
		r.Route("/transaction", func(r chi.Router) {
			r.Post("/", handlers.CreateTransaction)
			r.Get("/", handlers.ListTransactions)
			r.Get("/export", handlers.ExportTransactions)
			r.Get("/stats", handlers.GetTransactionStats)
			r.Get("/stats/cash-flow", handlers.GetCashFlow)

			r.Route("/{id}", func(r chi.Router) {
				r.Get("/", handlers.GetTransaction)
				r.Get("/detail", handlers.GetTransactionDetail)
				r.Put("/", handlers.UpdateTransaction)
				r.Delete("/", handlers.DeleteTransaction)
			})
		})

		// Notification : retrieving userID through context
		r.Route("/notification", func(r chi.Router) {
			r.Get("/", handlers.ListNotifications)
			r.Get("/unread-count", handlers.CountUnreadNotifications)
			r.Get("/catalog", handlers.GetNotificationCatalog)
			r.Route("/channels", func(r chi.Router) {
				r.Get("/", handlers.ListNotificationChannels)
				r.Post("/", handlers.CreateNotificationChannel)
				r.Put("/{id}", handlers.UpdateNotificationChannel)
				r.Delete("/{id}", handlers.DeleteNotificationChannel)
				r.Post("/{id}/test", handlers.TestNotificationChannel)
				r.Post("/test", handlers.TestNotificationChannelConfig)
			})
			r.Post("/recaps/test", handlers.SendTestRecap)
			r.Get("/rules", handlers.ListNotificationRules)
			r.Put("/rules", handlers.ReplaceNotificationRules)
			r.Put("/read-all", handlers.MarkAllNotificationsRead)
			r.Put("/{id}/read", handlers.MarkNotificationRead)
			r.Delete("/{id}", handlers.DeleteNotification)
		})

		// Audit trail (permission checked by the security service)
		r.Route("/audit", func(r chi.Router) {
			r.Get("/events", handlers.ListAuditEvents)
			r.Get("/suspicious-logins", handlers.ListSuspiciousLogins)
			r.Get("/logins-by-country", handlers.ListLoginCountries)
		})

		// Bank connections (Enable Banking, bring your own key): scoped by the userID of the context.
		// Every route calls Enable Banking or stores secrets: rate limited per user.
		r.Group(func(r chi.Router) {
			r.Use(limitByUser(bankRateLimit()))
			r.Get("/bank/credentials", handlers.GetBankCredentials)
			r.Put("/bank/credentials", handlers.SetBankCredentials)
			r.Delete("/bank/credentials", handlers.DeleteBankCredentials)
			r.Get("/bank/aspsps", handlers.ListBankASPSPs)
			r.Get("/bank/connections", handlers.ListBankConnections)
			r.Post("/bank/connections", handlers.StartBankConnection)
			r.Post("/bank/connections/{id}/renew", handlers.RenewBankConnection)
			r.Post("/bank/connections/{id}/sync", handlers.SyncBankConnection)
			r.Delete("/bank/connections/{id}", handlers.DeleteBankConnection)
		})

		// Accounts : scoped by the userID of the context
		r.Route("/account", func(r chi.Router) {
			r.Get("/", handlers.ListAccounts)
			r.Post("/", handlers.CreateAccount)

			r.Route("/{id}", func(r chi.Router) {
				r.Get("/", handlers.GetAccount)
				r.Put("/", handlers.UpdateAccount)
				r.Delete("/", handlers.DeleteAccount)

				r.Route("/credentials", func(r chi.Router) {
					r.Get("/", handlers.GetAccountCredentials)
					r.Put("/", handlers.SetAccountCredentials)
					r.Delete("/", handlers.DeleteAccountCredentials)
				})

				// Synchronization : runs and tests call external providers, rate limited per user
				r.Route("/sync", func(r chi.Router) {
					syncRateLimit := viper.GetInt("SYNC_RATE_LIMIT")
					if syncRateLimit == 0 {
						syncRateLimit = 6
					}
					syncRateWindow := viper.GetDuration("SYNC_RATE_WINDOW")
					if syncRateWindow == 0 {
						syncRateWindow = time.Minute
					}
					limiter := limitByUser(syncRateLimit, syncRateWindow)

					r.Get("/", handlers.GetAccountSync)
					r.Put("/", handlers.SetAccountSync)
					r.Delete("/", handlers.DeleteAccountSync)
					r.With(limiter).Post("/run", handlers.RunAccountSync)
					r.With(limiter).Post("/test", handlers.TestAccountSync)
					r.Get("/runs", handlers.ListAccountSyncRuns)
				})
				r.Get("/balances", handlers.ListAccountBalances)
			})
		})

		// Synchronization providers and history of the runs of the user
		r.Get("/sync/providers", handlers.ListSyncProviders)
		r.Get("/sync/runs", handlers.ListSyncRuns)
		r.Get("/sync/runs/{id}", handlers.GetSyncRunDetail)

		// Instance settings (permission admin.settings.update checked by the handler)
		r.With(audit.Middleware).Put("/admin/settings/signup", handlers.SetSignupEnabled)
		r.Get("/admin/settings/oidc", handlers.GetOIDCSettings)
		r.With(audit.Middleware).Put("/admin/settings/oidc", handlers.SetOIDCSettings)
		// Admin email settings (permissions checked by the user service)
		r.Route("/admin/settings/email", func(r chi.Router) {
			r.Get("/", handlers.GetEmailSettings)
			r.Put("/", handlers.UpdateEmailSettings)
			r.Post("/test", handlers.SendTestEmail)
		})

		// Admin synchronization history (permission checked by the sync service)
		r.Route("/admin/sync", func(r chi.Router) {
			r.Get("/runs", handlers.AdminListSyncRuns)
			r.Get("/stats", handlers.AdminSyncStats)
		})

		// Imports : scoped by the userID of the context
		// Export of the positions and the profile bundle (JSON backup) : scoped by the userID of the context
		r.Get("/export/profile", handlers.ExportProfile)
		r.Get("/export/tree", handlers.GetExportTree)
		r.Get("/export/positions", handlers.ExportPositions)

		r.Route("/import", func(r chi.Router) {
			r.Get("/", handlers.ListImports)
			r.Get("/presets", handlers.ListImportPresets)
			r.Get("/template", handlers.GetImportTemplate)
			r.Post("/profile", handlers.ImportProfile)
			r.Post("/preview", handlers.PreviewImport)

			r.Route("/{id}", func(r chi.Router) {
				r.Post("/commit", handlers.CommitImport)
				r.Delete("/", handlers.DeleteImport)
			})
		})

		// Portfolio : snapshots, performance and tax aid, scoped by the userID of the context
		r.Route("/portfolio", func(r chi.Router) {
			portfolioRateLimit := viper.GetInt("PORTFOLIO_RATE_LIMIT")
			if portfolioRateLimit == 0 {
				portfolioRateLimit = 6
			}
			portfolioRateWindow := viper.GetDuration("PORTFOLIO_RATE_WINDOW")
			if portfolioRateWindow == 0 {
				portfolioRateWindow = time.Minute
			}

			r.Get("/status", handlers.GetPortfolioStatus)
			r.With(limitByUser(portfolioRateLimit, portfolioRateWindow)).Post("/refresh", handlers.RefreshPortfolio)
			r.Get("/positions", handlers.GetPortfolioPositions)
			r.Get("/positions/{id}", handlers.GetPortfolioAssetPosition)
			r.Get("/series", handlers.GetPortfolioSeries)
			r.Get("/allocation", handlers.GetPortfolioAllocation)
			r.Get("/performance", handlers.GetPortfolioPerformance)
			r.Get("/top-flop", handlers.GetPortfolioTopFlop)
			r.Get("/income", handlers.GetPortfolioIncome)
			r.Get("/tax/{year}", handlers.GetPortfolioTaxReport)
			r.Get("/accounts", handlers.GetPortfolioAccountSummaries)
			r.Get("/accounts/{id}", handlers.GetPortfolioAccountSummary)
			r.Get("/brokers", handlers.GetPortfolioBrokerSummaries)
		})

		// Portfolio analysis : metrics, signals, settings and benchmarks (flat paths: other /analysis routes may be
		// registered separately, a second r.Route("/analysis") would panic)
		r.Get("/analysis/positions", handlers.GetAnalysisPositions)
		r.Get("/analysis/portfolio", handlers.GetAnalysisPortfolio)
		r.Get("/analysis/signals", handlers.GetAnalysisSignals)
		r.Get("/analysis/settings", handlers.GetAnalysisSettings)
		r.Put("/analysis/settings", handlers.UpdateAnalysisSettings)
		r.Get("/analysis/benchmarks", handlers.GetAnalysisBenchmarks)
		r.Put("/analysis/benchmarks/{asset_id}", handlers.SetAnalysisBenchmark)
		r.Post("/analysis/simulate-sale", handlers.SimulateSale)
		r.Post("/analysis/rebalance", handlers.Rebalance)
		r.Get("/analysis/targets", handlers.GetAllocationTargets)
		r.Put("/analysis/targets", handlers.ReplaceAllocationTargets)

		// Pricing : searches and refreshes call external providers, rate limited per user
		pricingRateLimit := viper.GetInt("PRICING_RATE_LIMIT")
		if pricingRateLimit == 0 {
			pricingRateLimit = 30
		}
		pricingRateWindow := viper.GetDuration("PRICING_RATE_WINDOW")
		if pricingRateWindow == 0 {
			pricingRateWindow = time.Minute
		}
		pricingLimiter := limitByUser(pricingRateLimit, pricingRateWindow)

		// Asset search (local assets and price providers)
		r.With(pricingLimiter).Get("/assets/search", handlers.SearchAssets)

		// Asset
		r.Route("/asset", func(r chi.Router) {
			r.Post("/", handlers.CreateAsset)
			r.Get("/", handlers.ListAssets)
			r.Get("/aliases", handlers.ListAssetAliases)
			r.With(pricingLimiter).Post("/prices/refresh", handlers.RefreshAllPrices)

			r.Route("/{id}", func(r chi.Router) {
				r.Get("/", handlers.GetAsset)
				r.Put("/", handlers.UpdateAsset)
				r.Delete("/", handlers.DeleteAsset)
				r.Put("/alias", handlers.SetAssetAlias)

				// Daily closes (manual prices for the assets with a manual price source)
				r.Route("/prices", func(r chi.Router) {
					r.Get("/", handlers.GetAssetPrices)
					r.Put("/", handlers.SetAssetManualPrice)
					r.With(pricingLimiter).Post("/refresh", handlers.RefreshAssetPrices)
					r.Delete("/{date}", handlers.DeleteAssetManualPrice)
				})
			})
		})
	}
}
