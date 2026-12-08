package v4

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	clusterApi "github.com/nutanix/ntnx-api-golang-clients/clustermgmt-go-client/v4/api"
	clusterClient "github.com/nutanix/ntnx-api-golang-clients/clustermgmt-go-client/v4/client"
	datapoliciesApi "github.com/nutanix/ntnx-api-golang-clients/datapolicies-go-client/v4/api"
	datapoliciesClient "github.com/nutanix/ntnx-api-golang-clients/datapolicies-go-client/v4/client"
	filesApi "github.com/nutanix/ntnx-api-golang-clients/files-go-client/v4/api"
	filesClient "github.com/nutanix/ntnx-api-golang-clients/files-go-client/v4/client"
	iamApi "github.com/nutanix/ntnx-api-golang-clients/iam-go-client/v4/api"
	iamClient "github.com/nutanix/ntnx-api-golang-clients/iam-go-client/v4/client"
	monitoringApi "github.com/nutanix/ntnx-api-golang-clients/monitoring-go-client/v4/api"
	monitoringClient "github.com/nutanix/ntnx-api-golang-clients/monitoring-go-client/v4/client"
	multidomainApi "github.com/nutanix/ntnx-api-golang-clients/multidomain-go-client/v4/api"
	multidomainClient "github.com/nutanix/ntnx-api-golang-clients/multidomain-go-client/v4/client"
	networkingApi "github.com/nutanix/ntnx-api-golang-clients/networking-go-client/v4/api"
	networkingClient "github.com/nutanix/ntnx-api-golang-clients/networking-go-client/v4/client"
	prismApi "github.com/nutanix/ntnx-api-golang-clients/prism-go-client/v4/api"
	prismClient "github.com/nutanix/ntnx-api-golang-clients/prism-go-client/v4/client"
	vmApi "github.com/nutanix/ntnx-api-golang-clients/vmm-go-client/v4/api"
	vmClient "github.com/nutanix/ntnx-api-golang-clients/vmm-go-client/v4/client"
	volumesApi "github.com/nutanix/ntnx-api-golang-clients/volumes-go-client/v4/api"
	volumesClient "github.com/nutanix/ntnx-api-golang-clients/volumes-go-client/v4/client"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"
	"github.com/nutanix-cloud-native/prism-go-client/environment/types"
)

const (
	defaultEndpointPort = "9440"
	authorizationHeader = "Authorization"
	ntnxAPIKeyHeaderKey = "X-ntnx-api-key"
)

// apiClient is an interface that defines methods for adding default headers to the API client.
type apiClient interface {
	AddDefaultHeader(key, value string)
	SetAdditionalCACertificates(certPEM []byte) error
}

// setAdditionalTrustBundle registers the caller-supplied PEM bundle with the API client so the
// endpoint's certificate can be verified against it. The SDK appends the bundle to the system
// trust store, so TLS verification stays enabled.
func setAdditionalTrustBundle(apiClient apiClient, credentials prismgoclient.Credentials) error {
	if credentials.AdditionalTrustBundle == "" {
		return nil
	}
	if err := apiClient.SetAdditionalCACertificates([]byte(credentials.AdditionalTrustBundle)); err != nil {
		return fmt.Errorf("failed to set additional trust bundle: %w", err)
	}
	return nil
}

// setAuthHeader sets the authentication header for the API client based on the provided credentials.
func setAuthHeader(apiClient apiClient, credentials prismgoclient.Credentials) {
	if credentials.APIKey != "" {
		apiClient.AddDefaultHeader(ntnxAPIKeyHeaderKey, credentials.APIKey)
		return
	}
	// Support service account mode via basic fields:
	// If Username equals the API token header key and Password contains the API key,
	// set the API key header instead of Basic auth.
	if strings.EqualFold(credentials.Username, ntnxAPIKeyHeaderKey) && credentials.Password != "" {
		apiClient.AddDefaultHeader(ntnxAPIKeyHeaderKey, credentials.Password)
		return
	}
	apiClient.AddDefaultHeader(
		authorizationHeader,
		fmt.Sprintf("Basic %s", base64.StdEncoding.EncodeToString([]byte(credentials.Username+":"+credentials.Password))))
}

// Client manages the V4 API
type Client struct {
	AlertsServiceApiInstance          *monitoringApi.AlertsServiceApi
	CategoriesApiInstance             *prismApi.CategoriesApi
	ClustersApiInstance               *clusterApi.ClustersApi
	DisksServiceApiInstance           *clusterApi.DisksServiceApi
	DomainManagerApiInstance          *prismApi.DomainManagerApi
	GpuProfilesApiInstance            *clusterApi.GpuProfilesApi
	ImagesApiInstance                 *vmApi.ImagesApi
	OvasApiInstance                   *vmApi.OvasApi
	StorageContainerAPI               *clusterApi.StorageContainersApi
	SubnetsApiInstance                *networkingApi.SubnetsApi
	SubnetIPReservationApi            *networkingApi.SubnetIPReservationApi
	TasksApiInstance                  *prismApi.TasksApi
	TemplatesApiInstance              *vmApi.TemplatesApi
	VolumeGroupsApiInstance           *volumesApi.VolumeGroupsApi
	VmApiInstance                     *vmApi.VmApi
	VmAntiAffinityPoliciesApiInstance *vmApi.VmAntiAffinityPoliciesApi
	VmProfilesApiInstance             *vmApi.VmProfileApi
	UsersApiInstance                  *iamApi.UsersServiceApi
	RolesApiInstance                  *iamApi.RolesServiceApi
	RoleMembershipApiInstance         *iamApi.RoleMembershipServiceApi
	OperationsApiInstance             *iamApi.OperationsServiceApi
	AuthorizationPoliciesApiInstance  *iamApi.AuthorizationPoliciesServiceApi
	ProtectionPoliciesApiInstance     *datapoliciesApi.ProtectionPoliciesApi
	RecoveryPlansApiInstance          *datapoliciesApi.RecoveryPlansApi
	ProjectsApiInstance               *multidomainApi.ProjectsApi
	ResourceGroupsApiInstance         *multidomainApi.ResourceGroupsApi
	filesAPIClient                    *filesClient.ApiClient
	filesNameServicesAPI              *filesApi.NameServicesApi
	readTimeout                       time.Duration
}

// WithReadTimeout sets the read timeout in minutes for large transfers (e.g. OVA/image). Zero keeps SDK default.
func WithReadTimeout(minutes int) types.ClientOption[Client] {
	return func(c *Client) error {
		if minutes > 0 {
			c.readTimeout = time.Duration(minutes) * time.Minute
		}
		return nil
	}
}

type endpointInfo struct {
	host string
	port int
}

// NewV4Client return an internal to operate V4 resources
func NewV4Client(credentials prismgoclient.Credentials, opts ...types.ClientOption[Client]) (*Client, error) {
	if credentials.APIKey != "" {
		if credentials.Endpoint == "" {
			return nil, fmt.Errorf("endpoint is required for api key auth")
		}
	} else {
		if credentials.Username == "" || credentials.Password == "" || credentials.Endpoint == "" {
			return nil, fmt.Errorf("username, password and endpoint are required for basic auth")
		}
	}

	v4Client := &Client{}

	for _, opt := range opts {
		if err := opt(v4Client); err != nil {
			return nil, fmt.Errorf("failed to apply client option: %v", err)
		}
	}

	if err := initVmApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create VM API instance: %v", err)
	}

	if err := initSubnetApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Subnet API instance: %v", err)
	}

	if err := initClusterApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Cluster API instance: %v", err)
	}

	if err := initPrismApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Tasks API instance: %v", err)
	}

	if err := initVolumesApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Volumes API instance: %v", err)
	}

	if err := initUsersApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Users API instance: %v", err)
	}

	if err := initRolesApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Roles API instance: %v", err)
	}

	if err := initRoleMembershipApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Role Membership API instance: %v", err)
	}

	if err := initOperationsApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Operations API instance: %v", err)
	}

	if err := initAuthorizationPoliciesApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Authorization Policies API instance: %v", err)
	}

	if err := initDataPoliciesApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Data Policies API instance: %v", err)
	}

	if err := initProjectsApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Projects API instance: %v", err)
	}

	if err := initAlertsServiceApiInstance(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Alerts API instance: %v", err)
	}

	if err := initFilesAPIClient(v4Client, credentials); err != nil {
		return nil, fmt.Errorf("failed to create Files API instance: %v", err)
	}

	return v4Client, nil
}

func initDataPoliciesApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := datapoliciesClient.NewApiClient()
	apiClientInstance.VerifySSL = !credentials.Insecure
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	apiClientInstance.SetUserName(credentials.Username)
	apiClientInstance.SetPassword(credentials.Password)
	if v4Client.readTimeout > 0 {
		apiClientInstance.ReadTimeout = v4Client.readTimeout
	}
	setAuthHeader(apiClientInstance, credentials)
	v4Client.ProtectionPoliciesApiInstance = datapoliciesApi.NewProtectionPoliciesApi(apiClientInstance)
	v4Client.RecoveryPlansApiInstance = datapoliciesApi.NewRecoveryPlansApi(apiClientInstance)
	return nil
}

func initVmApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := vmClient.NewApiClient()
	apiClientInstance.VerifySSL = !credentials.Insecure
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	apiClientInstance.SetUserName(credentials.Username)
	apiClientInstance.SetPassword(credentials.Password)
	if v4Client.readTimeout > 0 {
		apiClientInstance.ReadTimeout = v4Client.readTimeout
	}
	setAuthHeader(apiClientInstance, credentials)
	v4Client.VmApiInstance = vmApi.NewVmApi(apiClientInstance)
	v4Client.ImagesApiInstance = vmApi.NewImagesApi(apiClientInstance)
	v4Client.OvasApiInstance = vmApi.NewOvasApi(apiClientInstance)
	v4Client.TemplatesApiInstance = vmApi.NewTemplatesApi(apiClientInstance)
	v4Client.VmAntiAffinityPoliciesApiInstance = vmApi.NewVmAntiAffinityPoliciesApi(apiClientInstance)
	v4Client.VmProfilesApiInstance = vmApi.NewVmProfileApi(apiClientInstance)
	return nil
}

func initClusterApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := clusterClient.NewApiClient()
	apiClientInstance.VerifySSL = !credentials.Insecure
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.ClustersApiInstance = clusterApi.NewClustersApi(apiClientInstance)
	v4Client.GpuProfilesApiInstance = clusterApi.NewGpuProfilesApi(apiClientInstance)
	v4Client.DisksServiceApiInstance = clusterApi.NewDisksServiceApi(apiClientInstance)
	v4Client.StorageContainerAPI = clusterApi.NewStorageContainersApi(apiClientInstance)
	return nil
}

func initProjectsApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := multidomainClient.NewApiClient()
	apiClientInstance.VerifySSL = !credentials.Insecure
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.ProjectsApiInstance = multidomainApi.NewProjectsApi(apiClientInstance)
	v4Client.ResourceGroupsApiInstance = multidomainApi.NewResourceGroupsApi(apiClientInstance)
	return nil
}

func initPrismApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := prismClient.NewApiClient()
	apiClientInstance.VerifySSL = !credentials.Insecure
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.TasksApiInstance = prismApi.NewTasksApi(apiClientInstance)
	v4Client.CategoriesApiInstance = prismApi.NewCategoriesApi(apiClientInstance)
	v4Client.DomainManagerApiInstance = prismApi.NewDomainManagerApi(apiClientInstance)
	return nil
}

func initSubnetApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := networkingClient.NewApiClient()
	apiClientInstance.SetVerifySSL(!credentials.Insecure)
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.SubnetsApiInstance = networkingApi.NewSubnetsApi(apiClientInstance)
	v4Client.SubnetIPReservationApi = networkingApi.NewSubnetIPReservationApi(apiClientInstance)
	return nil
}

func initAlertsServiceApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := monitoringClient.NewApiClient()
	apiClientInstance.SetVerifySSL(!credentials.Insecure)
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.AlertsServiceApiInstance = monitoringApi.NewAlertsServiceApi(apiClientInstance)
	return nil
}

func initVolumesApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := volumesClient.NewApiClient()
	apiClientInstance.SetVerifySSL(!credentials.Insecure)
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.VolumeGroupsApiInstance = volumesApi.NewVolumeGroupsApi(apiClientInstance)
	return nil
}

func initUsersApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := iamClient.NewApiClient()
	apiClientInstance.SetVerifySSL(!credentials.Insecure)
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.UsersApiInstance = iamApi.NewUsersServiceApi(apiClientInstance)
	return nil
}

func initRolesApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := iamClient.NewApiClient()
	apiClientInstance.SetVerifySSL(!credentials.Insecure)
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.RolesApiInstance = iamApi.NewRolesServiceApi(apiClientInstance)
	return nil
}

func initOperationsApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := iamClient.NewApiClient()
	apiClientInstance.SetVerifySSL(!credentials.Insecure)
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.OperationsApiInstance = iamApi.NewOperationsServiceApi(apiClientInstance)
	return nil
}

func initRoleMembershipApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := iamClient.NewApiClient()
	apiClientInstance.SetVerifySSL(!credentials.Insecure)
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.RoleMembershipApiInstance = iamApi.NewRoleMembershipServiceApi(apiClientInstance)
	return nil
}

func initAuthorizationPoliciesApiInstance(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := iamClient.NewApiClient()
	apiClientInstance.SetVerifySSL(!credentials.Insecure)
	if err := setAdditionalTrustBundle(apiClientInstance, credentials); err != nil {
		return err
	}
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	setAuthHeader(apiClientInstance, credentials)
	v4Client.AuthorizationPoliciesApiInstance = iamApi.NewAuthorizationPoliciesServiceApi(apiClientInstance)
	return nil
}

func initFilesAPIClient(v4Client *Client, credentials prismgoclient.Credentials) error {
	ep, err := getEndpointInfo(credentials)
	if err != nil {
		return err
	}
	apiClientInstance := filesClient.NewApiClient()
	apiClientInstance.VerifySSL = !credentials.Insecure
	apiClientInstance.Host = ep.host
	apiClientInstance.Port = ep.port
	apiClientInstance.SetUserName(credentials.Username)
	apiClientInstance.SetPassword(credentials.Password)
	// Set authentication headers for API key modes only. For basic auth,
	// SetUserName/SetPassword above configures the basicAuth scheme which the
	// Files SDK's prepareRequest applies via SetBasicAuth. Adding an
	// Authorization default header on top would produce a duplicate header
	// that some Nutanix services (notably Files) reject with 408/503/504.
	setFilesAuthHeader(apiClientInstance, credentials)
	v4Client.filesAPIClient = apiClientInstance
	v4Client.filesNameServicesAPI = filesApi.NewNameServicesApi(apiClientInstance)
	// Files SDK v4.0.1-alpha.2 cannot add caller-supplied CA certificates to its transport.
	// AdditionalTrustBundle is therefore not applied to Files API requests.
	return nil
}

// setFilesAuthHeader sets authentication headers on the Files API client for
// API key auth modes. For basic auth (username + password), no default header
// is added because the Files SDK already applies basic auth via its internal
// basicAuth scheme in prepareRequest. Adding an Authorization default header
// would result in duplicate Authorization headers on the wire, which Nutanix
// Files servers reject with retriable HTTP error codes (408/503/504).
func setFilesAuthHeader(apiClient *filesClient.ApiClient, credentials prismgoclient.Credentials) {
	if credentials.APIKey != "" {
		apiClient.AddDefaultHeader(ntnxAPIKeyHeaderKey, credentials.APIKey)
		return
	}
	if strings.EqualFold(credentials.Username, ntnxAPIKeyHeaderKey) && credentials.Password != "" {
		apiClient.AddDefaultHeader(ntnxAPIKeyHeaderKey, credentials.Password)
		return
	}
	// Basic auth: do not add an Authorization default header. The Files SDK's
	// basicAuth scheme (configured by SetUserName/SetPassword) handles this.
}

func getEndpointInfo(credentials prismgoclient.Credentials) (*endpointInfo, error) {
	u, err := url.Parse(fmt.Sprintf("https://%s", credentials.Endpoint))
	if err != nil {
		return nil, err
	}
	h := u.Hostname()
	port := u.Port()
	if port == "" {
		port = defaultEndpointPort
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		return nil, fmt.Errorf("failed to convert port number to int: %v", err)
	}
	return &endpointInfo{
		host: h,
		port: p,
	}, nil
}
