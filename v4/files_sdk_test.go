package v4

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInitFilesAPIClient(t *testing.T) {
	client := &Client{}

	err := initFilesAPIClient(client, prismgoclient.Credentials{
		Username: "admin",
		Password: "password",
		Endpoint: "files.example.com",
		Insecure: true,
	})

	require.NoError(t, err)
	require.NotNil(t, client.filesAPIClient)
	assert.Equal(t, "files.example.com", client.filesAPIClient.Host)
	assert.Equal(t, 9440, client.filesAPIClient.Port)
	assert.False(t, client.filesAPIClient.VerifySSL)
}

func TestInitFilesAPIClientBasicAuthSendsOneAuthorizationHeader(t *testing.T) {
	var authHeaders []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeaders = r.Header.Values("Authorization")
		_, _ = w.Write([]byte(nameServicesResponse("NFSV4")))
	}))
	defer server.Close()

	client := newFilesSDKTestClient(t, server)
	version, err := client.FilesNFSVersion(context.Background())

	require.NoError(t, err)
	assert.Equal(t, FilesNFSVersionV4, version)
	// The Files SDK's basicAuth scheme produces exactly one Authorization
	// header via SetBasicAuth. Before this fix, setFilesAuthHeader added a
	// duplicate Authorization default header, causing the Files server to
	// reject the request with 408/503/504.
	require.Len(t, authHeaders, 1, "expected exactly one Authorization header, got %d: %v", len(authHeaders), authHeaders)
	assert.True(t, strings.HasPrefix(authHeaders[0], "Basic "), "expected Basic auth header, got %q", authHeaders[0])
}

func TestInitFilesAPIClientAPIKeyAuthUsesAPIKeyHeader(t *testing.T) {
	var headers http.Header
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header
		_, _ = w.Write([]byte(nameServicesResponse("NFSV3")))
	}))
	defer server.Close()

	client, err := NewV4Client(prismgoclient.Credentials{
		APIKey:   "test-api-key",
		Endpoint: strings.TrimPrefix(server.URL, "https://"),
		Insecure: true,
	})
	require.NoError(t, err)

	version, err := client.FilesNFSVersion(context.Background())

	require.NoError(t, err)
	assert.Equal(t, FilesNFSVersionV3, version)
	assert.Equal(t, "test-api-key", headers.Get("X-Ntnx-Api-Key"))
}

func TestInitFilesAPIClientDoesNotConfigureAdditionalTrustBundle(t *testing.T) {
	client := &Client{}

	err := initFilesAPIClient(client, prismgoclient.Credentials{
		Username:              "admin",
		Password:              "password",
		Endpoint:              "files.example.com",
		AdditionalTrustBundle: "not a PEM-encoded certificate",
	})

	require.NoError(t, err)
	require.NotNil(t, client.filesAPIClient)
}

func TestClientFilesNFSVersionUsesFilesSDK(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/files/v4.0.a2/config/file-server/name-services", r.URL.Path)
		_, _ = w.Write([]byte(`{"data":{"$objectType":"files.v4.config.NameServiceSpec","nfsVersion":"NFSV4"}}`))
	}))
	defer server.Close()

	client, err := NewV4Client(prismgoclient.Credentials{
		Username: "admin",
		Password: "password",
		Endpoint: strings.TrimPrefix(server.URL, "https://"),
		Insecure: true,
	})
	require.NoError(t, err)

	version, err := client.FilesNFSVersion(context.Background())

	require.NoError(t, err)
	assert.Equal(t, FilesNFSVersionV4, version)
}

func TestClientFilesNFSVersionUsesFilesSDKVersions(t *testing.T) {
	tests := []struct {
		name            string
		nfsVersion      string
		expectedVersion FilesNFSVersion
		expectedError   string
	}{
		{name: "NFSv3", nfsVersion: "NFSV3", expectedVersion: FilesNFSVersionV3},
		{name: "NFSv4", nfsVersion: "NFSV4", expectedVersion: FilesNFSVersionV4},
		{name: "NFSv3 and NFSv4", nfsVersion: "NFSV3V4", expectedVersion: FilesNFSVersionV3V4},
		{
			name:            "unknown version",
			nfsVersion:      "UNKNOWN",
			expectedVersion: FilesNFSVersionUnknown,
			expectedError:   "no usable NFS version",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(nameServicesResponse(tt.nfsVersion)))
			}))
			defer server.Close()

			client := newFilesSDKTestClient(t, server)
			version, err := client.FilesNFSVersion(context.Background())

			if tt.expectedError != "" {
				assert.ErrorContains(t, err, tt.expectedError)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.expectedVersion, version)
		})
	}
}

func TestClientFilesNFSVersionFromPC(t *testing.T) {
	const extID = "d8b59823-3416-4149-62c2-c8e86e1990d1"

	tests := []struct {
		name       string
		identifier string
	}{
		{name: "name", identifier: "prod-fs"},
		{name: "external ID", identifier: extID},
		{name: "FQDN", identifier: "PROD-FS.EXAMPLE.COM."},
		{name: "external IPv4 address", identifier: "10.15.98.173"},
		{name: "virtual IPv4 address", identifier: "10.15.98.174"},
		{name: "IPv6 address", identifier: "2001:db8::1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var nameServicesPath string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/files/v4.0.a2/config/file-servers":
					_, _ = w.Write([]byte(`{"data":[{"name":"files-a","extId":"other"},{"name":"prod-fs","extId":"` + extID + `","dnsDomainName":"example.com","externalNetworks":[{"ipAddresses":[{"ipv4":{"value":"10.15.98.173"}},{"ipv6":{"value":"2001:db8::1"}}],"virtualIpAddress":{"ipv4":{"value":"10.15.98.174"}}}]}]}`))
				default:
					nameServicesPath = r.URL.Path
					_, _ = w.Write([]byte(nameServicesResponse("NFSV3V4")))
				}
			}))
			defer server.Close()

			client := newFilesSDKTestClient(t, server)
			version, err := client.FilesNFSVersionFromPC(context.Background(), tt.identifier)

			require.NoError(t, err)
			assert.Equal(t, FilesNFSVersionV3V4, version)
			assert.Equal(t, "/api/files/v4.0.a2/config/file-servers/"+extID+"/name-services", nameServicesPath)
		})
	}
}

func TestClientFilesNFSVersionFromPCErrors(t *testing.T) {
	tests := []struct {
		name          string
		identifier    string
		listResponse  string
		nameResponse  string
		expectedError string
	}{
		{
			name:          "file server not found",
			identifier:    "missing",
			listResponse:  `{"data":[]}`,
			expectedError: "not found",
		},
		{
			name:          "file server has no external ID",
			identifier:    "prod-fs",
			listResponse:  `{"data":[{"name":"prod-fs"}]}`,
			expectedError: "has no external ID",
		},
		{
			name:          "invalid name-services response",
			identifier:    "prod-fs",
			listResponse:  `{"data":[{"name":"prod-fs","extId":"id-1"}]}`,
			nameResponse:  `{"data":{"nfsVersion":"NFSV3"}}`,
			expectedError: "invalid data type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/files/v4.0.a2/config/file-servers" {
					_, _ = w.Write([]byte(tt.listResponse))
					return
				}
				_, _ = w.Write([]byte(tt.nameResponse))
			}))
			defer server.Close()

			client := newFilesSDKTestClient(t, server)
			version, err := client.FilesNFSVersionFromPC(context.Background(), tt.identifier)

			assert.ErrorContains(t, err, tt.expectedError)
			assert.Equal(t, FilesNFSVersionUnknown, version)
		})
	}
}

func TestClientFilesNFSVersionRejectsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	version, err := (&Client{}).FilesNFSVersion(ctx)

	assert.Equal(t, FilesNFSVersionUnknown, version)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestClientFilesNFSVersionFromPCRejectsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	client := &Client{filesAPIClient: newFilesSDKTestClient(t, httptest.NewTLSServer(http.NotFoundHandler())).filesAPIClient}
	version, err := client.FilesNFSVersionFromPC(ctx, "prod-fs")

	assert.Equal(t, FilesNFSVersionUnknown, version)
	assert.ErrorIs(t, err, context.Canceled)
}

func newFilesSDKTestClient(t *testing.T, server *httptest.Server) *Client {
	t.Helper()

	client, err := NewV4Client(prismgoclient.Credentials{
		Username: "admin",
		Password: "password",
		Endpoint: strings.TrimPrefix(server.URL, "https://"),
		Insecure: true,
	})
	require.NoError(t, err)
	return client
}

func nameServicesResponse(version string) string {
	return `{"data":{"$objectType":"files.v4.config.NameServiceSpec","nfsVersion":"` + version + `"}}`
}
