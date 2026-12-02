package konnector

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"
	"github.com/nutanix-cloud-native/prism-go-client/internal"
)

const (
	absolutePath = "karbon"
	userAgent    = "nutanix"
	clientName   = "konnector"
)

// Client manages the Konnector API
type Client struct {
	httpClient                    *internal.Client
	clientOpts                    []internal.ClientOption
	Meta                          MetaService
	ClusterRegistrationOperations ClusterRegistrationOperations
}

// ClientOption is a type alias for functional options for Client
type ClientOption func(*Client) error

// WithRoundTripper overrides the transport for the underlying http client.
// The provided RoundTripper is used as-is; transport-level settings from
// Credentials (Insecure, ProxyURL) and WithCertificate / WithPEMEncodedCertBundle
// are not applied to it.
// Overriding transport is useful for testing against API Mocks.
// This is not recommended for production use.
func WithRoundTripper(transport http.RoundTripper) ClientOption {
	return func(c *Client) error {
		c.clientOpts = append(c.clientOpts, internal.WithRoundTripper(transport))
		return nil
	}
}

// WithCertificate sets the certificate for the client
func WithCertificate(certificate *x509.Certificate) ClientOption {
	return func(c *Client) error {
		c.clientOpts = append(c.clientOpts, internal.WithCertificate(certificate))
		return nil
	}
}

// WithPEMEncodedCertBundle sets the certificates for the client
func WithPEMEncodedCertBundle(certBundle []byte) ClientOption {
	return func(c *Client) error {
		for block, rest := pem.Decode(certBundle); block != nil; block, rest = pem.Decode(rest) {
			if block.Type != "CERTIFICATE" {
				return fmt.Errorf("unexpected PEM block type %q: was expecting CERTIFICATE", block.Type)
			}
			certs, err := x509.ParseCertificates(block.Bytes)
			if err != nil {
				return err
			}
			for _, cert := range certs {
				c.clientOpts = append(c.clientOpts, internal.WithCertificate(cert))
			}
		}
		return nil
	}
}

// NewKonnectorAPIClient return a internal to operate Konnector resources
func NewKonnectorAPIClient(credentials prismgoclient.Credentials, opts ...ClientOption) (*Client, error) {
	if credentials.URL == "" {
		return nil, fmt.Errorf("konnector client creation failed: " +
			"Please provide required details - Prism Central URL in provider configuration")
	}
	

	if credentials.APIKey == "" && (credentials.Username == "" || credentials.Password == "") {
		return nil, fmt.Errorf("konnector client creation failed: " +
			"Please provide required details - either API Key or Username and Password in provider configuration")
	}

	kc := &Client{
		clientOpts: []internal.ClientOption{
			internal.WithCredentials(&credentials),
			internal.WithUserAgent(userAgent),
			internal.WithAbsolutePath(absolutePath),
		},
	}
	for _, opt := range opts {
		if err := opt(kc); err != nil {
			return nil, err
		}
	}

	c, err := internal.NewClient(kc.clientOpts...)
	if err != nil {
		return nil, err
	}

	kc.httpClient = c
	kc.Meta = MetaOperations{httpClient: c}
	kc.ClusterRegistrationOperations = ClusterRegistrationOperations{httpClient: c}

	return kc, nil
}
