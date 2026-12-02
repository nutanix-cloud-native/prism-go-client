package v4

import (
	"context"
	"fmt"
	"iter"
	"slices"
	"sync"
	"time"

	"k8s.io/utils/ptr"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"
	"github.com/nutanix-cloud-native/prism-go-client/converged"
	"github.com/nutanix-cloud-native/prism-go-client/environment/types"
	v4prismGoClient "github.com/nutanix-cloud-native/prism-go-client/v4"

	gpuModels "github.com/nutanix/ntnx-api-golang-clients/clustermgmt-go-client/v4/models/clustermgmt/v4/ahv/config"
	clusterModels "github.com/nutanix/ntnx-api-golang-clients/clustermgmt-go-client/v4/models/clustermgmt/v4/config"
	dpModels "github.com/nutanix/ntnx-api-golang-clients/datapolicies-go-client/v4/models/datapolicies/v4/config"
	iamModels "github.com/nutanix/ntnx-api-golang-clients/iam-go-client/v4/models/iam/v4/authn"
	iamAuthzModels "github.com/nutanix/ntnx-api-golang-clients/iam-go-client/v4/models/iam/v4/authz"
	alertModels "github.com/nutanix/ntnx-api-golang-clients/monitoring-go-client/v4/models/monitoring/v4/serviceability"
	multidomainModels "github.com/nutanix/ntnx-api-golang-clients/multidomain-go-client/v4/models/multidomain/v4/config"
	subnetModels "github.com/nutanix/ntnx-api-golang-clients/networking-go-client/v4/models/networking/v4/config"
	networkingprismapi "github.com/nutanix/ntnx-api-golang-clients/networking-go-client/v4/models/prism/v4/config"
	prismModels "github.com/nutanix/ntnx-api-golang-clients/prism-go-client/v4/models/prism/v4/config"
	prismErrors "github.com/nutanix/ntnx-api-golang-clients/prism-go-client/v4/models/prism/v4/error"
	taskRequest "github.com/nutanix/ntnx-api-golang-clients/prism-go-client/v4/models/prism/v4/request/tasks"
	vmmModels "github.com/nutanix/ntnx-api-golang-clients/vmm-go-client/v4/models/vmm/v4/ahv/config"
	policyModels "github.com/nutanix/ntnx-api-golang-clients/vmm-go-client/v4/models/vmm/v4/ahv/policies"
	contentModels "github.com/nutanix/ntnx-api-golang-clients/vmm-go-client/v4/models/vmm/v4/content"
	volumeModels "github.com/nutanix/ntnx-api-golang-clients/volumes-go-client/v4/models/volumes/v4/config"
)

// EntityReferenceGetterKey is the key for the entity reference getter in the context
const EntityReferenceGetterKey = "entityReferenceGetter"

// Client struct for converged client
// It contains implementation for all required API operations grouped by service
type Client struct {
	converged.Client[
		policyModels.VmAntiAffinityPolicy,
		clusterModels.Cluster,
		clusterModels.VirtualGpuProfile,
		clusterModels.PhysicalGpuProfile,
		gpuModels.VirtualGpuProfile,
		gpuModels.PhysicalGpuProfile,
		clusterModels.Host,
		prismModels.Category,
		contentModels.Image,
		contentModels.FileDetail,
		clusterModels.StorageContainer,
		subnetModels.Subnet,
		networkingprismapi.TaskReference,
		vmmModels.Vm,
		vmmModels.Nic,
		vmmModels.Disk,
		prismModels.Task,
		prismErrors.AppMessage,
		volumeModels.VolumeGroup,
		volumeModels.VmAttachment,
		vmmModels.VmProfile,
		vmmModels.DeployVmFromVmProfileParams,
		prismModels.DomainManager,
		iamModels.User,
		iamAuthzModels.Role,
		iamAuthzModels.RoleMembership,
		iamAuthzModels.RoleMembershipProjection,
		iamAuthzModels.AuthorizationPolicy,
		iamAuthzModels.AuthorizationPolicyProjection,
		iamAuthzModels.Operation,
		contentModels.Template,
		contentModels.TemplateDeployment,
		contentModels.Ova,
		contentModels.FileDetail,
		dpModels.ProtectionPolicy,
		dpModels.RecoveryPlan,
		multidomainModels.Project,
		multidomainModels.ResourceGroup,
		clusterModels.Disk,
		alertModels.Alert,
	]

	client   *v4prismGoClient.Client
	cache    *ClientCache
	cacheKey string
	recreate func() (*Client, error)

	// credentials and opts are stashed by NewClient so that SelfHeal can rebuild
	// this client from scratch when it was not created via a ClientCache (in
	// which case recreate is nil). hasCredentials distinguishes "no credentials
	// stored" from the Credentials zero value, since Credentials has no natural
	// nil/zero sentinel of its own.
	credentials    prismgoclient.Credentials
	hasCredentials bool
	opts           []types.ClientOption[v4prismGoClient.Client]

	// healMu guards SelfHeal's rebuild-and-copy operation. Self-heal is expected
	// to fire rarely (roughly once per auth-session lifetime), so a full mutex
	// here adds no meaningful overhead: it is never taken on the normal request
	// hot path, only while a heal is in flight.
	//
	// This is a pointer (rather than an embedded sync.Mutex) so that SelfHeal's
	// "*c = *fresh" shallow copy does not copy a locked mutex value into c: all
	// clients created from the same *Client (via SelfHeal or otherwise) share
	// the same underlying lock.
	healMu *sync.Mutex
}

// NewClient creates a new converged client
func NewClient(credentials prismgoclient.Credentials, opts ...types.ClientOption[v4prismGoClient.Client]) (*Client, error) {
	v4sdkClient, err := v4prismGoClient.NewV4Client(credentials, opts...)
	if err != nil {
		return nil, err
	}
	client := NewClientFromV4SDKClient(v4sdkClient)
	client.credentials = credentials
	client.hasCredentials = true
	client.opts = opts
	return client, nil
}

// NewClientFromV4SDKClient creates a new converged client from a V4 SDK client
// It initializes the V4 client and creates the service implementations
func NewClientFromV4SDKClient(v4sdkClient *v4prismGoClient.Client) *Client {
	client := &Client{
		Client: converged.Client[
			policyModels.VmAntiAffinityPolicy,
			clusterModels.Cluster,
			clusterModels.VirtualGpuProfile,
			clusterModels.PhysicalGpuProfile,
			gpuModels.VirtualGpuProfile,
			gpuModels.PhysicalGpuProfile,
			clusterModels.Host,
			prismModels.Category,
			contentModels.Image,
			contentModels.FileDetail,
			clusterModels.StorageContainer,
			subnetModels.Subnet,
			networkingprismapi.TaskReference,
			vmmModels.Vm,
			vmmModels.Nic,
			vmmModels.Disk,
			prismModels.Task,
			prismErrors.AppMessage,
			volumeModels.VolumeGroup,
			volumeModels.VmAttachment,
			vmmModels.VmProfile,
			vmmModels.DeployVmFromVmProfileParams,
			prismModels.DomainManager,
			iamModels.User,
			iamAuthzModels.Role,
			iamAuthzModels.RoleMembership,
			iamAuthzModels.RoleMembershipProjection,
			iamAuthzModels.AuthorizationPolicy,
			iamAuthzModels.AuthorizationPolicyProjection,
			iamAuthzModels.Operation,
			contentModels.Template,
			contentModels.TemplateDeployment,
			contentModels.Ova,
			contentModels.FileDetail,
			dpModels.ProtectionPolicy,
			dpModels.RecoveryPlan,
			multidomainModels.Project,
			multidomainModels.ResourceGroup,
			clusterModels.Disk,
			alertModels.Alert,
		]{
			AntiAffinityPolicies:  NewAntiAffinityPoliciesService(v4sdkClient),
			Clusters:              NewClustersService(v4sdkClient),
			Categories:            NewCategoriesService(v4sdkClient),
			Images:                NewImagesService(v4sdkClient),
			StorageContainers:     NewStorageContainersService(v4sdkClient),
			Subnets:               NewSubnetsService(v4sdkClient),
			VMs:                   NewVMsService(v4sdkClient),
			Tasks:                 NewTasksService(v4sdkClient),
			VolumeGroups:          NewVolumeGroupsService(v4sdkClient),
			VMProfiles:            NewVMProfilesService(v4sdkClient),
			DomainManager:         NewDomainManagerService(v4sdkClient),
			Users:                 NewUsersService(v4sdkClient),
			Roles:                 NewRolesService(v4sdkClient),
			RoleMemberships:       NewRoleMembershipsService(v4sdkClient),
			AuthorizationPolicies: NewAuthorizationPoliciesService(v4sdkClient),
			Operations:            NewOperationsService(v4sdkClient),
			Templates:             NewTemplatesService(v4sdkClient),
			Ovas:                  NewOvasService(v4sdkClient),
			DataPolicies: converged.DataPolicies[dpModels.ProtectionPolicy, dpModels.RecoveryPlan]{
				ProtectionPolicies: NewProtectionPoliciesService(v4sdkClient),
				RecoveryPlans:      NewRecoveryPlansService(v4sdkClient),
			},
			Projects:       NewProjectsService(v4sdkClient),
			ResourceGroups: NewResourceGroupsService(v4sdkClient),
			Disks:          NewDisksService(v4sdkClient),
			Alerts:         NewAlertsService(v4sdkClient),
		},
		client: v4sdkClient,
		healMu: &sync.Mutex{},
	}
	client.rebindServices()

	return client
}

// rebindServices points every service's back-reference at c itself. This is
// required after NewClientFromV4SDKClient constructs services referencing a
// different, throwaway Client value (itself), and again after SelfHeal
// shallow-copies a freshly built Client's fields into an existing pointer
// (the copied services still point at the discarded fresh Client).
func (c *Client) rebindServices() {
	c.AntiAffinityPolicies.(*AntiAffinityPoliciesService).converged = c
	c.Clusters.(*ClustersService).converged = c
	c.Categories.(*CategoriesService).converged = c
	c.Images.(*ImagesService).converged = c
	c.StorageContainers.(*StorageContainersService).converged = c
	c.Subnets.(*SubnetsService).converged = c
	c.VMs.(*VMsService).converged = c
	c.Tasks.(*TasksService).converged = c
	c.VolumeGroups.(*VolumeGroupsService).converged = c
	c.VMProfiles.(*VMProfilesService).converged = c
	c.DomainManager.(*DomainManagerService).converged = c
	c.Users.(*UsersService).converged = c
	c.Roles.(*RolesService).converged = c
	c.RoleMemberships.(*RoleMembershipsService).converged = c
	c.AuthorizationPolicies.(*AuthorizationPoliciesService).converged = c
	c.Operations.(*OperationsService).converged = c
	c.Templates.(*TemplatesService).converged = c
	c.Ovas.(*OvasService).converged = c
	c.DataPolicies.ProtectionPolicies.(*ProtectionPoliciesService).converged = c
	c.DataPolicies.RecoveryPlans.(*RecoveryPlansService).converged = c
	c.Projects.(*ProjectsService).converged = c
	c.ResourceGroups.(*ResourceGroupsService).converged = c
	c.Disks.(*DisksService).converged = c
	c.Alerts.(*AlertsService).converged = c
}

// Operation struct async PC task operation
// It contains the async PC task details and the results
type Operation[T any] struct {
	lock               *sync.Mutex
	affectedEntityRefs []prismModels.EntityReference
	entityUUIDs        []string
	entitiesAffected   int
	taskUUID           string
	taskStatus         converged.TaskStatus
	taskErrors         []error
	client             *v4prismGoClient.Client
	entityGetter       func(ctx context.Context, uuid string) (*T, error)
	result             []*T
}

// NewOperation creates a new Operation for the given PC async task UUID and client.
func NewOperation[T any](
	taskUUID string,
	client *v4prismGoClient.Client,
	entityGetter func(ctx context.Context, uuid string) (*T, error)) *Operation[T] {
	return &Operation[T]{
		lock:         &sync.Mutex{},
		entityUUIDs:  make([]string, 0),
		taskUUID:     taskUUID,
		taskStatus:   converged.TaskStatusQueued,
		taskErrors:   make([]error, 0),
		client:       client,
		entityGetter: entityGetter,
	}
}

// Wait waits for the PC async task to complete and returns the entities affected.
func (o *Operation[T]) Wait(ctx context.Context) ([]*T, error) {
	var result []*T

	var task prismModels.Task
	var err error

	taskStatusValue := prismModels.TASKSTATUS_UNKNOWN
	taskStatus := &taskStatusValue

	for *taskStatus != prismModels.TASKSTATUS_SUCCEEDED {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("task wait canceled: %w", ctx.Err())
		default:
			// Wait for the task to complete
			time.Sleep(1 * time.Second)

			task, err = CallAPI[*prismModels.GetTaskApiResponse, prismModels.Task](
				o.client.TasksApiInstance.ServiceClient.GetTaskById(ctx,
					&taskRequest.GetTaskByIdRequest{
						ExtId: &o.taskUUID,
					},
				),
			)

			if err != nil {
				return nil, fmt.Errorf("failed to get task %s: %w", o.taskUUID, err)
			}

			taskStatus = task.Status
			if taskStatus == nil {
				return nil, fmt.Errorf("task %s status is nil", o.taskUUID)
			}

			o.setTaskStatus(ConvertTaskStatus(*taskStatus))

			if *taskStatus == prismModels.TASKSTATUS_FAILED {
				msgs := prismMessagesFromAppMessages(task.ErrorMessages)
				for _, pm := range msgs {
					if pm.Message == "" {
						continue
					}
					o.appendTaskError(fmt.Errorf("task %s error: %s", o.taskUUID, pm.Message))
				}
				return nil, &converged.TaskFailedError{TaskUUID: o.taskUUID, Messages: msgs}
			}
		}

		if task.EntitiesAffected != nil {
			o.setEntitiesAffected(len(task.EntitiesAffected))
			o.setAffectedEntityRefs(task.EntitiesAffected)
		}

		for _, entityRef := range task.EntitiesAffected {
			if entityRef.ExtId == nil {
				return nil, fmt.Errorf("task %s affected entity reference is nil or has no UUID", o.taskUUID)
			}

			// TODO: Get rid of this check when we will be sure that the correct amount of entities is returned (see comment below)
			// STATE: 2025-09-23 - Ilya Alekseyev - On VM creation sometimes returns duplicates.
			if slices.Contains(o.entityUUIDs, *entityRef.ExtId) {
				continue
			}

			o.appendEntityUUID(*entityRef.ExtId)
		}
	}

	for _, uuid := range o.entityUUIDs {
		entity, err := o.entityGetter(ctx, uuid)
		// TODO: Uncomment this when we will be sure that the correct amount of entities is returned
		// STATE: 2025-07-29 - Ilya Alekseyev - On VM creation sometimes returns multiple entities some of those can not be found.
		// if entity == nil {
		// 	return nil, fmt.Errorf("entity %s not found", uuid)
		// }

		// TODO: Get rid of this check when we will be sure that the correct amount of entities is returned (see comment above)
		if entity != nil {
			if err != nil {
				return nil, fmt.Errorf("failed to get entity %s: %w", uuid, err)
			}

			result = append(result, entity)
		}
	}

	// Set results
	o.setResults(result)

	return result, nil
}

// Results returns the results of the PC async task operation.
func (o *Operation[T]) Results() ([]*T, error) {
	if o.taskStatus == converged.TaskStatusFailed || o.taskStatus == converged.TaskStatusCanceled || o.taskStatus == converged.TaskStatusCanceling {
		return nil, converged.ErrTaskFailed
	}

	if o.taskStatus != converged.TaskStatusSucceeded {
		return nil, converged.ErrTaskNotComplete
	}

	if o.result == nil {
		return nil, converged.ErrTaskResultsNotReady
	}

	return o.result, nil
}

// UUID returns the UUID of the PC async task.
func (o *Operation[T]) UUID() string {
	return o.taskUUID
}

// Status returns the status of the PC async task.
func (o *Operation[T]) Status() converged.TaskStatus {
	return o.taskStatus
}

// Errors returns the errors of the PC async task.
func (o *Operation[T]) Errors() []error {
	return o.taskErrors
}

func (o *Operation[T]) setTaskStatus(status converged.TaskStatus) {
	o.lock.Lock()
	defer o.lock.Unlock()
	o.taskStatus = status
}

func (o *Operation[T]) setAffectedEntityRefs(entityRefs []prismModels.EntityReference) {
	o.lock.Lock()
	defer o.lock.Unlock()
	o.affectedEntityRefs = slices.Clone(entityRefs)
}

func (o *Operation[T]) GetAffectedEntityRefs() ([]any, error) {
	o.lock.Lock()
	defer o.lock.Unlock()
	entityRefs := make([]any, len(o.affectedEntityRefs))
	for i, entityRef := range o.affectedEntityRefs {
		entityRefs[i] = &entityRef
	}
	return entityRefs, nil
}

func (o *Operation[T]) setEntitiesAffected(count int) {
	o.lock.Lock()
	defer o.lock.Unlock()
	o.entitiesAffected = count
}

func (o *Operation[T]) appendTaskError(err error) {
	o.lock.Lock()
	defer o.lock.Unlock()

	o.taskErrors = append(o.taskErrors, err)
}

// prismMessagesFromAppMessages copies every task AppMessage. Message may be
// unset while Code and ErrorGroup are still populated, so those entries are kept.
func prismMessagesFromAppMessages(msgs []prismErrors.AppMessage) []converged.PrismMessage {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]converged.PrismMessage, 0, len(msgs))
	for _, msg := range msgs {
		out = append(out, converged.PrismMessage{
			Code:       ptr.Deref(msg.Code, ""),
			ErrorGroup: ptr.Deref(msg.ErrorGroup, ""),
			Message:    ptr.Deref(msg.Message, ""),
		})
	}
	return out
}

func (o *Operation[T]) appendEntityUUID(uuid string) {
	o.lock.Lock()
	defer o.lock.Unlock()
	o.entityUUIDs = append(o.entityUUIDs, uuid)
}

func (o *Operation[T]) setResults(results []*T) {
	o.lock.Lock()
	defer o.lock.Unlock()
	o.result = results
}

// IsDone checks if the PC async task is finished.
func (o *Operation[T]) IsDone() bool {
	return o.taskStatus == converged.TaskStatusSucceeded ||
		o.taskStatus == converged.TaskStatusFailed ||
		o.taskStatus == converged.TaskStatusCanceled ||
		o.taskStatus == converged.TaskStatusCanceling
}

// IsSuccess checks if the PC async task is successful.
func (o *Operation[T]) IsSuccess() bool {
	return o.taskStatus == converged.TaskStatusSucceeded
}

// IsFailed checks if the PC async task is failed.
func (o *Operation[T]) IsFailed() bool {
	return o.taskStatus == converged.TaskStatusFailed
}

// NewIterator creates a new iterator for the given list function and options.
func NewIterator[R APIResponse, T any](
	ctx context.Context,
	listFunc func(context.Context, *V4ODataParams) (R, error),
	opts ...converged.ODataOption,
) converged.Iterator[T] {
	var zero T

	iterFunc := func(yield func(T, error) bool) {
		var items []T
		var err error

		iterateAllPages := false
		totalCount := 0
		batchIndex := 0
		totalIndex := 0

		reqParams, err := OptsToV4ODataParams(opts...)
		if err != nil {
			return
		}

		page := 0
		if reqParams.Limit != nil && reqParams.Page == nil {
			reqParams.Page = ptr.To(page)
		}

		if reqParams.Page == nil {
			reqParams.Page = ptr.To(page) // Start from the first page
			reqParams.Limit = nil         // Let API use the default limit
			iterateAllPages = true        // Iterate through all pages
		}

		for {
			select {
			case <-ctx.Done():
				return
			default:
				// continue with the loop
			}

			// Get next page
			items, totalCount, err = CallListAPI[R, T](listFunc(ctx, reqParams))
			if err != nil {
				yield(zero, err)
				return
			}

			for batchIndex < len(items) && totalIndex < totalCount {
				select {
				case <-ctx.Done():
					return
				default:
					// continue with the loop
				}

				if !yield(items[batchIndex], nil) {
					return
				}

				totalIndex += 1
				batchIndex += 1
			}

			if totalIndex >= totalCount || !iterateAllPages || len(items) == 0 {
				return // All items have been yielded or we are not iterating through all pages
			}

			reqParams.Page = ptr.To(*reqParams.Page + 1) // Move to the next page
			batchIndex = 0
		}
	}

	return converged.Iterator[T](iter.Seq2[T, error](iterFunc))
}

// GetPrismEntityReference try to convert the entity reference to the prism entity reference.
func GetPrismEntityReference(entityRef any) (*prismModels.EntityReference, error) {
	entityRefValue, ok := entityRef.(*prismModels.EntityReference)
	if !ok {
		return nil, fmt.Errorf("entity reference is not a *prismModels.EntityReference")
	}
	return entityRefValue, nil
}

// GetPrismEntityReferenceSlice try to convert the entity reference slice to the prism entity reference slice.
func GetPrismEntityReferenceSlice(entityRefs []any) ([]*prismModels.EntityReference, error) {
	entityRefsValue := make([]*prismModels.EntityReference, len(entityRefs))
	for i, entityRef := range entityRefs {
		entityRefValue, err := GetPrismEntityReference(entityRef)
		if err != nil {
			return nil, fmt.Errorf("failed to get prism entity reference: %w", err)
		}
		entityRefsValue[i] = entityRefValue
	}
	return entityRefsValue, nil
}
