package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// PayWayConfig stores ABA PayWay configuration.
type PayWayConfig struct {
	MerchantID    string
	PublicKey     string
	RSAPublicKey  string
	RSAPrivateKey string
	APIURL        string
	CallbackURL   string
}

// PayWay holds the global ABA PayWay configuration.
var PayWay PayWayConfig

// LoadPayWayConfig loads ABA PayWay credentials from environment variables.
func LoadPayWayConfig() error {

	// Read ABA credentials from environment variables.
	PayWay = PayWayConfig{
		MerchantID:    strings.TrimSpace(os.Getenv("ABA_MERCHANT_ID")),
		PublicKey:     strings.TrimSpace(os.Getenv("ABA_PUBLIC_KEY")),
		RSAPublicKey:  normalizePEM(os.Getenv("ABA_RSA_PUBLIC_KEY")),
		RSAPrivateKey: normalizePEM(os.Getenv("ABA_RSA_PRIVATE_KEY")),
		APIURL:        strings.TrimSpace(os.Getenv("ABA_PAYWAY_URL")),
		CallbackURL:   strings.TrimSpace(os.Getenv("ABA_CALLBACK_URL")),
	}

	// Validate required credentials.
	if PayWay.MerchantID == "" {
		return errors.New("ABA_MERCHANT_ID is required")
	}

	if PayWay.PublicKey == "" {
		return errors.New("ABA_PUBLIC_KEY is required")
	}

	if PayWay.APIURL == "" {
		return errors.New("ABA_PAYWAY_URL is required")
	}

	if PayWay.CallbackURL == "" {
		return errors.New("ABA_CALLBACK_URL is required")
	}

	// Validate ABA API URL.
	if err := validateHTTPSURL(PayWay.APIURL); err != nil {
		return fmt.Errorf("invalid ABA_PAYWAY_URL: %w", err)
	}

	// Localhost is useful for development, but cannot receive PayWay callbacks.
	callback, err := url.ParseRequestURI(PayWay.CallbackURL)
	if err != nil || callback.Host == "" ||
		(callback.Scheme != "https" && !(callback.Scheme == "http" && callback.Hostname() == "localhost")) {
		return errors.New("ABA_CALLBACK_URL must be HTTPS or http://localhost for development")
	}

	// Confirm the URL points to the Purchase API.
	parsedURL, _ := url.ParseRequestURI(PayWay.APIURL)

	if !strings.HasSuffix(
		strings.TrimRight(parsedURL.Path, "/"),
		"/payments/purchase",
	) {
		return errors.New(
			"ABA_PAYWAY_URL must point to the payments/purchase endpoint",
		)
	}

	return nil
}

// validateHTTPSURL checks whether a URL is a valid HTTPS URL.
func validateHTTPSURL(rawURL string) error {
	parsedURL, err := url.ParseRequestURI(rawURL)
	if err != nil {
		return err
	}

	if parsedURL.Scheme != "https" || parsedURL.Host == "" {
		return errors.New("URL must be a valid HTTPS URL")
	}

	return nil
}

// normalizePEM supports both real newlines and escaped newline characters.
func normalizePEM(value string) string {
	value = strings.TrimSpace(value)

	// Convert literal \n into actual newline characters.
	value = strings.ReplaceAll(value, `\n`, "\n")

	return value
}
