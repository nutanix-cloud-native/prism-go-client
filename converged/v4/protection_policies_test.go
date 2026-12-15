// Package v4 provides integration tests for the converged client protection policies service.
//
// These tests require a real Nutanix Prism Central environment and should be run
// with the following environment variables set:
//   - NUTANIX_ENDPOINT: The Prism Central endpoint URL
//   - NUTANIX_USERNAME: Username for authentication
//   - NUTANIX_PASSWORD: Password for authentication
//
// To run these tests:
//
//	go test -v ./converged/v4 -run TestProtectionPoliciesIntegration
//	go test -v ./converged/v4 -run TestProtectionPoliciesService_ErrorHandling
//	go test -v ./converged/v4 -run TestProtectionPoliciesService_UnsupportedODataOptions
package v4

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"
	"github.com/nutanix-cloud-native/prism-go-client/converged"
	"github.com/nutanix-cloud-native/prism-go-client/internal/testhelpers"
	v4prismGoClient "github.com/nutanix-cloud-native/prism-go-client/v4"

	dpModels "github.com/nutanix/ntnx-api-golang-clients/datapolicies-go-client/v4/models/datapolicies/v4/config"
	dpPrism "github.com/nutanix/ntnx-api-golang-clients/datapolicies-go-client/v4/models/prism/v4/config"
	prismModels "github.com/nutanix/ntnx-api-golang-clients/prism-go-client/v4/models/prism/v4/config"
)

// TestProtectionPoliciesIntegration tests the client.DataPolicies.ProtectionPolicies with real Nutanix API calls.
func TestProtectionPoliciesIntegration(t *testing.T) {
	creds := testhelpers.CredentialsFromEnvironment(t)
	if strings.Contains(creds.Endpoint, prismEndpointDummyValue) {
		t.Skip("Skipping integration test: NUTANIX_ENDPOINT not set")
	}

	client, err := NewClient(creds)
	require.NoError(t, err)
	require.NotNil(t, client)

	ctx := context.Background()

	t.Run("ListProtectionPolicies", func(t *testing.T) {
		policies, err := client.DataPolicies.ProtectionPolicies.List(ctx, converged.WithLimit(10))
		assert.NoError(t, err)
		assert.NotNil(t, policies)
		assert.GreaterOrEqual(t, len(policies), 0)
	})

	t.Run("ListProtectionPoliciesWithValidOptions", func(t *testing.T) {
		policies, err := client.DataPolicies.ProtectionPolicies.List(ctx,
			converged.WithPage(0),
			converged.WithLimit(5),
			converged.WithSelect("extId,name"),
			converged.WithOrderBy("name asc"),
		)
		assert.NoError(t, err)
		assert.NotNil(t, policies)
	})

	t.Run("GetProtectionPolicy", func(t *testing.T) {
		policies, err := client.DataPolicies.ProtectionPolicies.List(ctx, converged.WithLimit(1))
		require.NoError(t, err)

		if len(policies) == 0 {
			t.Skip("No protection policies available for testing")
		}

		uuid := *policies[0].ExtId
		require.NotEmpty(t, uuid)

		policy, err := client.DataPolicies.ProtectionPolicies.Get(ctx, uuid)
		assert.NoError(t, err)
		assert.NotNil(t, policy)
		assert.Equal(t, uuid, *policy.ExtId)
	})

	t.Run("NewIterator", func(t *testing.T) {
		iter := client.DataPolicies.ProtectionPolicies.NewIterator(ctx, converged.WithLimit(5))
		require.NotNil(t, iter)

		var count int
		for _, err := range iter {
			if err != nil {
				t.Logf("Iterator error: %v", err)
				break
			}
			count++
		}
		assert.GreaterOrEqual(t, count, 0)
	})
}

// TestProtectionPoliciesCreateAsync_WithRequestID_Live exercises CreateAsync against a
// real Prism Central: clones an existing policy under a unique name, stamps
// WithRequestID, verifies a second create with the same request id is idempotent
// (same task ExtId), then deletes the created policy.
func TestProtectionPoliciesCreateAsync_WithRequestID_Live(t *testing.T) {
	creds := testhelpers.CredentialsFromEnvironment(t)
	if strings.Contains(creds.Endpoint, prismEndpointDummyValue) {
		t.Skip("Skipping integration test: NUTANIX_ENDPOINT not set")
	}

	client, err := NewClient(creds)
	require.NoError(t, err)
	require.NotNil(t, client)

	ctx := context.Background()
	existing, err := client.DataPolicies.ProtectionPolicies.List(ctx, converged.WithLimit(1))
	require.NoError(t, err)
	if len(existing) == 0 {
		t.Skip("No protection policies available to clone for create test")
	}

	src, err := client.DataPolicies.ProtectionPolicies.Get(ctx, *existing[0].ExtId)
	require.NoError(t, err)

	suffix := uuid.NewString()[:8]
	cat, err := client.Categories.Create(ctx, &prismModels.Category{
		Key:         ptr.To(fmt.Sprintf("pgo-reqid-%s", suffix)),
		Value:       ptr.To("test"),
		Description: ptr.To("prism-go-client live WithRequestID test; safe to delete"),
	})
	require.NoError(t, err)
	require.NotNil(t, cat.ExtId)
	categoryID := *cat.ExtId
	t.Logf("created throwaway category extId=%s", categoryID)
	t.Cleanup(func() {
		if err := client.Categories.Delete(context.Background(), categoryID); err != nil {
			t.Logf("cleanup delete of category %s failed: %v", categoryID, err)
		}
	})

	name := fmt.Sprintf("pgo-reqid-%s", suffix)
	policy := cloneProtectionPolicyForCreate(src, name, categoryID)
	requestID := uuid.NewString()

	createCtx := WithRequestID(ctx, requestID)
	op1, err := client.DataPolicies.ProtectionPolicies.CreateAsync(createCtx, policy)
	require.NoError(t, err, "CreateAsync with WithRequestID should succeed")
	require.NotNil(t, op1)
	task1 := op1.UUID()
	require.NotEmpty(t, task1)
	t.Logf("first CreateAsync task=%s requestID=%s name=%s", task1, requestID, name)

	op2, err := client.DataPolicies.ProtectionPolicies.CreateAsync(WithRequestID(ctx, requestID), policy)
	require.NoError(t, err, "retry CreateAsync with same request id should succeed")
	require.NotNil(t, op2)
	task2 := op2.UUID()
	t.Logf("retry CreateAsync task=%s", task2)
	assert.Equal(t, task1, task2, "same NTNX-Request-Id should return the same task")

	waitCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	created, err := op1.Wait(waitCtx)
	require.NoError(t, err, "create task should complete")
	require.NotEmpty(t, created)
	require.NotNil(t, created[0].ExtId)
	createdID := *created[0].ExtId
	t.Logf("created protection policy extId=%s", createdID)

	t.Cleanup(func() {
		delCtx, delCancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer delCancel()
		if err := client.DataPolicies.ProtectionPolicies.Delete(delCtx, createdID); err != nil {
			t.Logf("cleanup delete of policy %s failed: %v", createdID, err)
		}
	})

	got, err := client.DataPolicies.ProtectionPolicies.Get(ctx, createdID)
	require.NoError(t, err)
	require.NotNil(t, got.Name)
	assert.Equal(t, name, *got.Name)

	matches, err := client.DataPolicies.ProtectionPolicies.List(ctx,
		converged.WithFilter(fmt.Sprintf("name eq '%s'", name)),
		converged.WithLimit(10),
	)
	require.NoError(t, err)
	assert.Len(t, matches, 1, "idempotent create must not leave duplicate policies")
}

// cloneProtectionPolicyForCreate builds a create body from an existing policy,
// clearing server-assigned identifiers and binding a dedicated category so the
// request does not conflict with the source policy.
func cloneProtectionPolicyForCreate(src *dpModels.ProtectionPolicy, name, categoryID string) *dpModels.ProtectionPolicy {
	out := &dpModels.ProtectionPolicy{
		Name:                      ptr.To(name),
		Description:               ptr.To("prism-go-client live WithRequestID test; safe to delete"),
		CategoryIds:               []string{categoryID},
		ReplicationLocations:      append([]dpModels.ReplicationLocation(nil), src.ReplicationLocations...),
		ReplicationConfigurations: make([]dpModels.ReplicationConfiguration, len(src.ReplicationConfigurations)),
	}
	for i, cfg := range src.ReplicationConfigurations {
		cloned := cfg
		if cloned.Schedule != nil {
			sched := *cloned.Schedule
			sched.ScheduleExtId = nil
			cloned.Schedule = &sched
		}
		out.ReplicationConfigurations[i] = cloned
	}
	return out
}

// TestProtectionPoliciesService_ErrorHandling tests error handling for nil client.
func TestProtectionPoliciesService_ErrorHandling(t *testing.T) {
	service := NewProtectionPoliciesService(nil)
	require.NotNil(t, service)
	ctx := context.Background()

	t.Run("Get_NilClient", func(t *testing.T) {
		_, err := service.Get(ctx, "test-id")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "client is not initialized")
	})

	t.Run("List_NilClient", func(t *testing.T) {
		_, err := service.List(ctx)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "client is not initialized")
	})

	t.Run("NewIterator_NilClient", func(t *testing.T) {
		iter := service.NewIterator(ctx)
		assert.Nil(t, iter)
	})

	t.Run("Create_NilClient", func(t *testing.T) {
		policy := &dpModels.ProtectionPolicy{}
		_, err := service.Create(ctx, policy)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "client is not initialized")
	})

	t.Run("CreateAsync_NilClient", func(t *testing.T) {
		policy := &dpModels.ProtectionPolicy{}
		_, err := service.CreateAsync(ctx, policy)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "client is not initialized")
	})

	t.Run("Update_NilClient", func(t *testing.T) {
		policy := &dpModels.ProtectionPolicy{}
		_, err := service.Update(ctx, "test-id", policy)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "client is not initialized")
	})

	t.Run("UpdateAsync_NilClient", func(t *testing.T) {
		policy := &dpModels.ProtectionPolicy{}
		_, err := service.UpdateAsync(ctx, "test-id", policy)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "client is not initialized")
	})

	t.Run("Delete_NilClient", func(t *testing.T) {
		err := service.Delete(ctx, "test-id")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "client is not initialized")
	})

	t.Run("DeleteAsync_NilClient", func(t *testing.T) {
		_, err := service.DeleteAsync(ctx, "test-id")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "client is not initialized")
	})
}

// TestProtectionPoliciesService_UnsupportedODataOptions tests that apply and expand options are rejected.
func TestProtectionPoliciesService_UnsupportedODataOptions(t *testing.T) {
	service := NewProtectionPoliciesService(&v4prismGoClient.Client{})
	require.NotNil(t, service)
	ctx := context.Background()

	t.Run("List_WithExpand", func(t *testing.T) {
		_, err := service.List(ctx, converged.WithExpand("config"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "apply and expand options are not supported for listing")
		assert.Contains(t, err.Error(), "protection policy")
	})

	t.Run("List_WithApply", func(t *testing.T) {
		_, err := service.List(ctx, converged.WithApply("groupby((extId))"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "apply and expand options are not supported for listing")
		assert.Contains(t, err.Error(), "protection policy")
	})

	t.Run("List_WithExpandAndLimit", func(t *testing.T) {
		_, err := service.List(ctx, converged.WithExpand("config"), converged.WithLimit(5))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "apply and expand options are not supported for listing")
	})

	t.Run("NewIterator_WithExpand", func(t *testing.T) {
		iter := service.NewIterator(ctx, converged.WithExpand("config"))
		require.NotNil(t, iter)

		var gotError error
		for _, err := range iter {
			gotError = err
			break
		}
		require.Error(t, gotError)
		assert.Contains(t, gotError.Error(), "apply and expand options are not supported for listing")
	})

	t.Run("NewIterator_WithApply", func(t *testing.T) {
		iter := service.NewIterator(ctx, converged.WithApply("groupby((extId))"))
		require.NotNil(t, iter)

		var gotError error
		for _, err := range iter {
			gotError = err
			break
		}
		require.Error(t, gotError)
		assert.Contains(t, gotError.Error(), "apply and expand options are not supported for listing")
	})
}

// newProtectionPoliciesServiceAgainstServer builds a ProtectionPoliciesService whose
// datapolicies API client is pointed at the given test HTTP server.
func newProtectionPoliciesServiceAgainstServer(t *testing.T, server *httptest.Server) *ProtectionPoliciesService {
	t.Helper()

	u, err := url.Parse(server.URL)
	require.NoError(t, err)
	host, portStr, err := net.SplitHostPort(u.Host)
	require.NoError(t, err)
	port, err := strconv.Atoi(portStr)
	require.NoError(t, err)

	v4c, err := v4prismGoClient.NewV4Client(prismgoclient.Credentials{
		Endpoint: u.Host,
		Username: "admin",
		Password: "password",
		Insecure: true,
	})
	require.NoError(t, err)

	api := v4c.ProtectionPoliciesApiInstance.ApiClient
	api.Scheme = "http"
	api.Host = host
	api.Port = port
	// Avoid a pre-flight version negotiation round-trip against the test server.
	api.AllowVersionNegotiation = false

	return NewProtectionPoliciesService(v4c)
}

// createProtectionPolicyResponseBody returns a marshalled CreateProtectionPolicyApiResponse
// carrying a TaskReference, matching what Prism Central returns for an accepted create.
func createProtectionPolicyResponseBody(t *testing.T, taskExtID string) []byte {
	t.Helper()
	resp := &dpModels.CreateProtectionPolicyApiResponse{}
	require.NoError(t, resp.SetData(dpPrism.TaskReference{
		ObjectType_: ptr.To("prism.v4.config.TaskReference"),
		ExtId:       ptr.To(taskExtID),
	}))
	body, err := json.Marshal(resp)
	require.NoError(t, err)
	return body
}

// TestProtectionPoliciesCreateAsync_HonoursRequestIDHeader verifies that a request id
// set on the context via WithRequestID is sent as the Ntnx-Request-Id header on the
// CreateProtectionPolicy request, and that exactly one such header value reaches the
// wire (i.e. the SDK does not also inject its own random one).
func TestProtectionPoliciesCreateAsync_HonoursRequestIDHeader(t *testing.T) {
	const requestID = "my-idempotency-key"
	body := createProtectionPolicyResponseBody(t, "task-ext-id")

	var captured http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer server.Close()

	service := newProtectionPoliciesServiceAgainstServer(t, server)

	ctx := WithRequestID(context.Background(), requestID)
	op, err := service.CreateAsync(ctx, &dpModels.ProtectionPolicy{Name: ptr.To("test-policy")})
	require.NoError(t, err)
	require.NotNil(t, op)

	values := captured.Values("Ntnx-Request-Id")
	require.Len(t, values, 1, "expected exactly one request-id header, got %v", values)
	assert.Equal(t, requestID, values[0])
}

// TestProtectionPoliciesCreateAsync_NoRequestID_NoDuplicateHeader verifies that when
// the caller does not set a request id, the SDK still sends exactly one generated value.
func TestProtectionPoliciesCreateAsync_NoRequestID_NoDuplicateHeader(t *testing.T) {
	body := createProtectionPolicyResponseBody(t, "task-ext-id")

	var captured http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer server.Close()

	service := newProtectionPoliciesServiceAgainstServer(t, server)

	op, err := service.CreateAsync(context.Background(), &dpModels.ProtectionPolicy{Name: ptr.To("test-policy")})
	require.NoError(t, err)
	require.NotNil(t, op)

	values := captured.Values("Ntnx-Request-Id")
	assert.Len(t, values, 1, "expected exactly one request-id header, got %v", values)
	assert.NotEmpty(t, values[0])
}
