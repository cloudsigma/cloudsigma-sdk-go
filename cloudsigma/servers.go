package cloudsigma

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const serversBasePath = "servers"

// ServersService handles communication with the servers related methods of
// the CloudSigma API.
//
// CloudSigma API docs: https://cloudsigma-docs.readthedocs.io/en/latest/servers.html
type ServersService service

// Server represents a CloudSigma server.
type Server struct {
	// Jobs is response-only raw JSON captured by SDK service decoders.
	// It is excluded from request marshaling and direct json.Unmarshal.
	// Nil means absent; explicit null and empty arrays remain distinguishable.
	// No job schema or completion semantics are inferred.
	Jobs               json.RawMessage        `json:"-"`
	AutoStart          bool                   `json:"auto_start,omitempty"`
	Context            bool                   `json:"context,omitempty"`
	CPU                int                    `json:"cpu,omitempty"`
	CPUType            string                 `json:"cpu_type,omitempty"`
	CPUsInsteadOfCores bool                   `json:"cpus_instead_of_cores,omitempty"`
	Drives             []ServerDrive          `json:"drives,omitempty"`
	EnableNuma         bool                   `json:"enable_numa,omitempty"`
	EnclavePageCaches  []EnclavePageCache     `json:"epcs,omitempty"`
	Hypervisor         string                 `json:"hypervisor,omitempty"`
	Memory             int                    `json:"mem,omitempty"`
	Meta               map[string]interface{} `json:"meta,omitempty"`
	Name               string                 `json:"name,omitempty"`
	NICs               []ServerNIC            `json:"nics,omitempty"`
	Owner              *ResourceLink          `json:"owner,omitempty"`
	PublicKeys         []Keypair              `json:"pubkeys,omitempty"`
	ResourceURI        string                 `json:"resource_uri,omitempty"`
	Runtime            *ServerRuntime         `json:"runtime,omitempty"`
	SMP                int                    `json:"smp,omitempty"`
	Status             string                 `json:"status,omitempty"`
	Tags               []Tag                  `json:"tags,omitempty"`
	UUID               string                 `json:"uuid,omitempty"`
	VNCPassword        string                 `json:"vnc_password,omitempty"`
}

// ServerDrive represents a CloudSigma drive attached to a server.
type ServerDrive struct {
	BootOrder  int    `json:"boot_order,omitempty"`
	DevChannel string `json:"dev_channel,omitempty"`
	Device     string `json:"device,omitempty"`
	Drive      *Drive `json:"drive,omitempty"`
}

// EnclavePageCache represents a protected memory region for enclaves in a server.
type EnclavePageCache struct {
	Size int `json:"size,omitempty"`
}

// ServerNIC represents a CloudSigma network interface card attached to a server.
type ServerNIC struct {
	BootOrder        int                    `json:"boot_order,omitempty"`
	FirewallPolicy   *FirewallPolicy        `json:"firewall_policy,omitempty"`
	IP4Configuration *ServerIPConfiguration `json:"ip_v4_conf,omitempty"`
	IP6Configuration *ServerIPConfiguration `json:"ip_v6_conf,omitempty"`
	MACAddress       string                 `json:"mac,omitempty"`
	Model            string                 `json:"model,omitempty"`
	VLAN             *VLAN                  `json:"vlan,omitempty"`
}

// ServerRuntime represents a CloudSigma server runtime information.
type ServerRuntime struct {
	RuntimeNICs []ServerRuntimeNIC `json:"nics,omitempty"`
}

// ServerRuntimeNIC represents a CloudSigma server's network interface card runtime.
type ServerRuntimeNIC struct {
	InterfaceType string          `json:"interface_type,omitempty"`
	IPv4          ServerRuntimeIP `json:"ip_v4,omitempty"`
	IPv6          ServerRuntimeIP `json:"ip_v6,omitempty"`
}

// ServerRuntimeIP represents a CloudSigma server's runtime IP configuration.
type ServerRuntimeIP struct {
	ResourceURI string `json:"resource_uri,omitempty"`
	UUID        string `json:"uuid,omitempty"`
}

// ServerIPConfiguration represents a CloudSigma public IP configuration.
type ServerIPConfiguration struct {
	Type      string `json:"conf,omitempty"`
	IPAddress *IP    `json:"ip,omitempty"`
}

// ServerAction represents a CloudSigma server action.
type ServerAction struct {
	Action string `json:"action,omitempty"`
	Result string `json:"result,omitempty"`
	UUID   string `json:"uuid,omitempty"`
}

// ServerCreateRequest represents a request to create a server.
type ServerCreateRequest struct {
	Servers []Server `json:"objects"`
}

// ServerUpdateRequest represents a request to update a server.
type ServerUpdateRequest struct {
	*Server
}

type serversRoot struct {
	Meta    *Meta            `json:"meta,omitempty"`
	Servers []serverResponse `json:"objects"`
}

// List provides a detailed list of servers to which the authenticated user
// has access.
//
// CloudSigma API docs: https://cloudsigma-docs.readthedocs.io/en/latest/servers.html#detailed-listing
func (s *ServersService) List(ctx context.Context) ([]Server, *Response, error) {
	path := fmt.Sprintf("%v/detail/", serversBasePath)

	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}

	root := new(serversRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	if m := root.Meta; m != nil {
		resp.Meta = m
	}

	return root.values(), resp, nil
}

// Get provides detailed information for server identified by uuid.
//
// CloudSigma API docs: https://cloudsigma-docs.readthedocs.io/en/latest/servers.html#server-runtime-and-server-details
func (s *ServersService) Get(ctx context.Context, uuid string) (*Server, *Response, error) {
	if uuid == "" {
		return nil, nil, ErrEmptyArgument
	}

	path := fmt.Sprintf("%v/%v/", serversBasePath, uuid)

	req, err := s.client.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}

	server := new(serverResponse)
	resp, err := s.client.Do(ctx, req, server)
	if err != nil {
		return nil, resp, err
	}

	return (*Server)(server), resp, nil
}

// Create makes a new virtual server with given payload.
//
// Redirects are refused; the initial outcome is unknown. Do not blindly retry.
//
// CloudSigma API docs: https://cloudsigma-docs.readthedocs.io/en/latest/servers.html#creating
func (s *ServersService) Create(ctx context.Context, createRequest *ServerCreateRequest) ([]Server, *Response, error) {
	if createRequest == nil {
		return nil, nil, ErrEmptyPayloadNotAllowed
	}

	path := fmt.Sprintf("%v/", serversBasePath)

	req, err := s.client.NewRequest(http.MethodPost, path, createRequest)
	if err != nil {
		return nil, nil, err
	}

	root := new(serversRoot)
	resp, err := s.client.doResourceAction(ctx, req, root, ErrServerCreateRedirect)
	if err != nil {
		return nil, resp, err
	}

	return root.values(), resp, nil
}

// Update edits a server identified by uuid without modifying the supplied server. Used also for attaching NIC’s
// and drives to servers. Note that if a server is running, only name, meta,
// and tags fields can be changed, and all other changes to the definition
// of a running server will be ignored.
//
// CloudSigma API docs: https://cloudsigma-docs.readthedocs.io/en/latest/servers.html#editing
func (s *ServersService) Update(ctx context.Context, uuid string, updateRequest *ServerUpdateRequest) (*Server, *Response, error) {
	if uuid == "" {
		return nil, nil, ErrEmptyArgument
	}
	if updateRequest == nil || updateRequest.Server == nil {
		return nil, nil, ErrEmptyPayloadNotAllowed
	}

	path := fmt.Sprintf("%v/%v/", serversBasePath, uuid)

	// Clear the wire UUID on a copy, preserving caller-owned state.
	payload := *updateRequest.Server
	payload.UUID = ""

	req, err := s.client.NewRequest(http.MethodPut, path, &ServerUpdateRequest{Server: &payload})
	if err != nil {
		return nil, nil, err
	}

	server := new(serverResponse)
	resp, err := s.client.Do(ctx, req, server)
	if err != nil {
		return nil, resp, err
	}

	return (*Server)(server), resp, nil
}

// Delete removes a single server identified by uuid.
//
// CloudSigma API docs: https://cloudsigma-docs.readthedocs.io/en/latest/servers.html#deleting
func (s *ServersService) Delete(ctx context.Context, uuid string) (*Response, error) {
	if uuid == "" {
		return nil, ErrEmptyArgument
	}

	path := fmt.Sprintf("%v/%v/", serversBasePath, uuid)

	req, err := s.client.NewRequest(http.MethodDelete, path, nil)
	if err != nil {
		return nil, err
	}

	return s.client.Do(ctx, req, nil)
}

// Start sends 'start' action and starts a server with specific uuid.
//
// CloudSigma API docs: https://cloudsigma-docs.readthedocs.io/en/latest/servers.html#start
func (s *ServersService) Start(ctx context.Context, uuid string) (*ServerAction, *Response, error) {
	return s.doAction(ctx, uuid, "start")
}

// Stop sends 'stop' action and stops a server with specific uuid.
//
// CloudSigma API docs: https://cloudsigma-docs.readthedocs.io/en/latest/servers.html#stop
func (s *ServersService) Stop(ctx context.Context, uuid string) (*ServerAction, *Response, error) {
	return s.doAction(ctx, uuid, "stop")
}

// Shutdown sends an ACPI shutdowns to a server with specific UUID for a minute.
//
// CloudSigma API docs: https://cloudsigma-docs.readthedocs.io/en/latest/servers.html#acpi-shutdown
func (s *ServersService) Shutdown(ctx context.Context, uuid string) (*ServerAction, *Response, error) {
	return s.doAction(ctx, uuid, "shutdown")
}

func (s *ServersService) doAction(ctx context.Context, uuid, action string) (*ServerAction, *Response, error) {
	return s.doActionAvoid(ctx, uuid, action, nil)
}

func (s *ServersService) doActionAvoid(ctx context.Context, uuid, action string, avoid []string) (*ServerAction, *Response, error) {
	if uuid == "" || action == "" {
		return nil, nil, ErrEmptyArgument
	}

	// SDK route-segment policy, not public UUID grammar. This intentionally
	// rejects previously accepted arbitrary nonempty strings before construction.
	for _, c := range uuid {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return nil, nil, fmt.Errorf("invalid server identifier")
		}
	}

	suffix, err := serverAvoidQuery(avoid)
	if err != nil {
		return nil, nil, err
	}
	path := fmt.Sprintf("%v/%v/action/?do=%v", serversBasePath, uuid, action) + suffix

	// The public Start/Stop/Shutdown examples specify an empty JSON object.
	// A successful acknowledgment does not establish lifecycle completion.
	// Redirects are refused; the initial outcome is unknown. Do not blindly retry.
	req, err := s.client.NewRequest(http.MethodPost, path, struct{}{})
	if err != nil {
		return nil, nil, err
	}

	serverAction := new(ServerAction)
	resp, err := s.client.doResourceAction(ctx, req, serverAction, ErrServerPowerRedirect)
	if err != nil {
		return nil, resp, err
	}

	return serverAction, resp, nil
}

func (r *serversRoot) values() []Server {
	if r.Servers == nil {
		return nil
	}
	values := make([]Server, len(r.Servers))
	for i := range values {
		values[i] = Server(r.Servers[i])
	}
	return values
}
