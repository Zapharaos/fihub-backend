package otp

import (
	"fmt"
	"github.com/Zapharaos/fihub-backend/cmd/auth/app/otp/templates"
	"github.com/Zapharaos/lingo"
	"go.uber.org/zap"
	"golang.org/x/text/language"
	"time"
)

// BuildOtpEmailContents prepares the email contents for OTP verification
func BuildOtpEmailContents(userLanguage language.Tag, otp string, timeLimit time.Duration) (subject, plainTextContent, htmlContent string, err error) {
	// Get localizer
	loc, _, err := lingo.GetLocalizer(userLanguage)
	if err != nil {
		zap.L().Error("Failed to get localizer", zap.Error(err))
		return
	}

	// Prepare email data with translations
	subject = lingo.MustTranslate(loc, &lingo.Message{ID: "EmailOtpTitle"})
	plainTextContent = lingo.MustTranslate(loc, &lingo.Message{
		ID: "EmailOtpPlainTextContent",
		Data: map[string]interface{}{
			"Otp": otp,
		},
	})

	// Prepare email html template
	htmlContentTemplate := templates.NewOtpTemplate(templates.OtpData{
		OTP:      otp,
		Greeting: lingo.MustTranslate(loc, &lingo.Message{ID: "EmailGreeting"}),
		MainContent: lingo.MustTranslate(loc, &lingo.Message{
			ID: "EmailOtpContentForgotPassword",
			Data: map[string]interface{}{
				"Duration": fmt.Sprintf("%d", int(timeLimit.Minutes())),
			},
		}),
		DoNotShare: lingo.MustTranslate(loc, &lingo.Message{ID: "EmailOtpDoNotShare"}),
	})

	// Prepare email layout labels
	labels := templates.LayoutLabels{
		Help: lingo.MustTranslate(loc, &lingo.Message{ID: "EmailFooterHelp"}),
		Copyrights: lingo.MustTranslate(loc, &lingo.Message{
			ID: "EmailFooterCopyrights",
			Data: map[string]interface{}{
				"Year": time.Now().Year(),
			},
		}),
	}

	// Render email html content
	htmlContent, err = templates.Build(htmlContentTemplate, labels)
	if err != nil {
		// Log error and use plain text content instead of HTML
		zap.L().Error("Render email content", zap.Error(err))
		htmlContent = plainTextContent
	}

	return
}
