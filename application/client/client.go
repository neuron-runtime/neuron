// Package client provides the Go client for interacting with the Xiron runtime
// API. It abstracts the underlying transport (local socket or remote HTTP) and
// handles protocol serialization for assemblies, instances, and executions.
package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/xiron-runtime/xiron/application/connection"
	wsmessage "github.com/xiron-runtime/xiron/shared/protocol/websocket"
	"github.com/xiron-runtime/xiron/shared/types/core"
	"github.com/xiron-runtime/xiron/shared/types/protocol"
)

// Client facilitates communication with the xiron server.
// It utilizes a connection interface to allow for seamless switching
// between local socket and remote HTTP communication.
type Client struct {
	conn connection.Connection
}

// New creates a new Client using the provided Connection interface.
func New(conn connection.Connection) *Client {
	return &Client{conn: conn}
}

// NewLocal initializes a Client configured to communicate over a local Unix domain socket.
func NewLocal(socketPath string) *Client {
	return New(connection.NewLocal(socketPath))
}

// NewRemote initializes a Client configured to communicate with a remote HTTP endpoint.
func NewRemote(endpoint string) *Client {
	return New(connection.NewRemote(endpoint))
}

// Close terminates the underlying connection and releases associated resources.
func (c *Client) Close() error {
	return c.conn.Close()
}

// Health pings the server to verify it is reachable and operational.
func (c *Client) Health(ctx context.Context) error {
	return c.conn.Health(ctx)
}

// ListInstances retrieves all currently registered assemblies instances from the server.
func (c *Client) ListInstances(ctx context.Context, queryPath string) ([]protocol.InstanceResponse, error) {
	var response struct {
		Data []protocol.InstanceResponse `json:"data"`
	}

	var path string

	if queryPath == "" || queryPath == "/" {
		path = protocol.InstancesPath
	} else {
		path = protocol.InstancesPath + queryPath
	}

	if err := c.conn.Do(ctx, http.MethodGet, path, nil, &response); err != nil {
		return nil, err
	}

	return response.Data, nil
}

// EnsureInstance verifies the existence of a assemblies instance by its key,
// creating a new instance on the server if it does not already exist.
func (c *Client) EnsureInstance(ctx context.Context, key protocol.InstanceKey, assembly *core.Assembly) (protocol.InstanceResponse, error) {
	if assembly == nil {
		return protocol.InstanceResponse{}, fmt.Errorf("assemblies is required")
	}

	var response struct {
		Data protocol.InstanceResponse `json:"data"`
	}

	req := protocol.CreateInstanceRequest{
		Key:      key,
		Assembly: assembly,
	}

	if err := c.conn.Do(ctx, http.MethodPost, protocol.InstancesPath, req, &response); err != nil {
		return protocol.InstanceResponse{}, err
	}

	return response.Data, nil
}

// Execute triggers a workflow execution on a specific instance using the provided input data.
// If mode is "detach", it returns immediately with ExecuteResponse (HTTP 202).
// Otherwise, it waits for completion and returns ExecutionResult (HTTP 200).
func (c *Client) Execute(ctx context.Context, instanceKey protocol.InstanceKey, assembly *core.Assembly, params map[string]any, mode string) (protocol.ExecutionResult, error) {
	if instanceKey.AssemblyID == "" {
		return protocol.ExecutionResult{}, fmt.Errorf("instance AssemblyID is required")
	}

	instance, err := c.EnsureInstance(ctx, instanceKey, assembly)
	if err != nil {
		return protocol.ExecutionResult{}, err
	}

	req := protocol.ExecuteRequest{
		Params: params,
		Mode:   mode,
	}

	endpoint := protocol.InstanceExecutions(instance.ID)

	if mode == "detach" {
		var response struct {
			Data protocol.ExecuteResponse `json:"data"`
		}
		if err := c.conn.Do(ctx, http.MethodPost, endpoint, req, &response); err != nil {
			return protocol.ExecutionResult{}, err
		}
		return protocol.ExecutionResult{
			ExecutionID: response.Data.ExecutionID,
			InstanceID:  response.Data.InstanceID,
			Status:      response.Data.Status,
		}, nil
	}

	var response struct {
		Data protocol.ExecutionResult `json:"data"`
	}
	if err := c.conn.Do(ctx, http.MethodPost, endpoint, req, &response); err != nil {
		return protocol.ExecutionResult{}, err
	}
	return response.Data, nil
}

// ExecuteByKey triggers a workflow execution on the assembly identified by key,
// without sending the assembly definition. The server lazily creates the instance
// from the durable registered assembly on the first execution.
func (c *Client) ExecuteByKeyOrTarget(ctx context.Context, key protocol.InstanceKey, target string, params map[string]any, mode string) (protocol.ExecutionResult, error) {
	if key.AssemblyID == "" && target == "" {
		return protocol.ExecutionResult{}, fmt.Errorf("instance AssemblyID or Name is required")
	}

	req := protocol.ExecuteRequest{
		Params: params,
		Mode:   mode,
	}

	k := target

	if k == "" {
		k = key.ColonString()
	}

	endpoint := protocol.InstanceExecutions(k)

	if mode == "detach" {
		var response struct {
			Data protocol.ExecuteResponse `json:"data"`
		}
		if err := c.conn.Do(ctx, http.MethodPost, endpoint, req, &response); err != nil {
			return protocol.ExecutionResult{}, err
		}
		return protocol.ExecutionResult{
			ExecutionID: response.Data.ExecutionID,
			InstanceID:  response.Data.InstanceID,
			Status:      response.Data.Status,
		}, nil
	}

	var response struct {
		Data protocol.ExecutionResult `json:"data"`
	}
	if err := c.conn.Do(ctx, http.MethodPost, endpoint, req, &response); err != nil {
		return protocol.ExecutionResult{}, err
	}
	return response.Data, nil
}

// Run executes the Assembly named by selector and returns its result in one
// synchronous request.
//
// It is the simple execution entry point, matching the POST /v1/run facade: the
// request body carries only params, the Assembly is addressed by the URL, and
// the response is the Assembly result (or the execution's terminal error). It
// never returns execution history. Callers that need to start, stream, or cancel
// an execution use ExecuteByKeyOrTarget with the advanced resources.
func (c *Client) Run(ctx context.Context, selector string, params map[string]any) (protocol.ExecutionResult, error) {
	if selector == "" {
		return protocol.ExecutionResult{}, fmt.Errorf("assembly selector is required")
	}

	req := protocol.RunRequest{Params: params}

	var response struct {
		Data protocol.ExecutionResult `json:"data"`
	}
	if err := c.conn.Do(ctx, http.MethodPost, protocol.Run(selector), req, &response); err != nil {
		return protocol.ExecutionResult{}, err
	}
	return response.Data, nil
}

// StreamExecutionEvents connects to the SSE stream for an execution and calls
// the emit callback for each StreamEvent received. It blocks until the stream
// ends or the context is cancelled.
func (c *Client) StreamExecutionEvents(ctx context.Context, instanceID string, executionID core.ID, emit func(protocol.StreamEvent) error) error {
	endpoint := protocol.ExecutionEventsStream(instanceID, string(executionID))

	return c.conn.Stream(ctx, http.MethodGet, endpoint, nil, func(data []byte) error {
		var evt protocol.StreamEvent
		if err := json.Unmarshal(data, &evt); err != nil {
			return fmt.Errorf("unmarshal stream event: %w", err)
		}
		return emit(evt)
	})
}

// Result retrieves the resolved Assembly result for an execution within the
// specified instance. Both IDs are required: execution IDs are identifiers,
// not authorization capabilities. It calls the endpoint once and does not poll
// events or depend on a live execution stream.
//
// A non-terminal execution returns HTTP 409. Unknown executions and
// cross-instance mismatches both return HTTP 404.
func (c *Client) Result(ctx context.Context, instanceID, executionID string) (protocol.ExecutionResultResponse, error) {
	if instanceID == "" {
		return protocol.ExecutionResultResponse{}, fmt.Errorf("instance ID is required")
	}
	if executionID == "" {
		return protocol.ExecutionResultResponse{}, fmt.Errorf("execution ID is required")
	}

	var response struct {
		Data protocol.ExecutionResultResponse `json:"data"`
	}
	endPoint := protocol.ExecutionResultURL(instanceID, executionID)
	if err := c.conn.Do(ctx, http.MethodGet, endPoint, nil, &response); err != nil {
		return protocol.ExecutionResultResponse{}, err
	}
	return response.Data, nil
}

// StreamExecutionEventsWS connects to the WebSocket stream for an execution and
// calls the emit callback for each StreamEvent received. It subscribes to the
// execution's room and blocks until the stream ends or the context is
// cancelled. It returns connection.ErrWebSocketUnavailable when the underlying
// connection cannot open a WebSocket session.
func (c *Client) StreamExecutionEventsWS(ctx context.Context, instanceID string, executionID core.ID, emit func(protocol.StreamEvent) error) error {
	if instanceID == "" {
		return fmt.Errorf("instance ID is required")
	}
	if executionID == "" {
		return fmt.Errorf("execution ID is required")
	}

	stream, err := c.conn.OpenWebSocket(ctx, protocol.WebSocketPath)
	if err != nil {
		return err
	}
	defer stream.Close()

	room := wsmessage.ExecutionRoom(instanceID, string(executionID))
	requestID := core.NewID("req_")

	if err := stream.Subscribe(ctx, room, string(requestID)); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		msg, err := stream.Receive(ctx)
		if err != nil {
			return err
		}

		switch msg.Type {
		case wsmessage.MessageError:
			if msg.Error != nil {
				return fmt.Errorf("xiron-engine websocket error: %s: %s", msg.Error.Code, msg.Error.Message)
			}
		case wsmessage.MessageEvent:
			var evt protocol.StreamEvent
			if err := json.Unmarshal(msg.Data, &evt); err != nil {
				return fmt.Errorf("unmarshal websocket event: %w", err)
			}
			if err := emit(evt); err != nil {
				return err
			}
		}
	}
}

// ListExecutions retrieves all executions recorded for the instance identified
// by instanceID. It returns an empty slice when the instance has no executions.
func (c *Client) ListExecutions(ctx context.Context, instanceID string) ([]protocol.ExecutionItem, error) {
	return c.ListInstanceExecutions(ctx, instanceID, "")
}

// ListInstanceExecutions retrieves executions recorded for the instance
// identified by instanceID. When query is non-empty it is appended to the
// executions endpoint as-is (including the leading "?"), allowing callers to
// filter by status or other server-supported query parameters.
func (c *Client) ListInstanceExecutions(ctx context.Context, instanceID, query string) ([]protocol.ExecutionItem, error) {
	if instanceID == "" {
		return nil, fmt.Errorf("instance ID is required")
	}

	var response struct {
		Data []protocol.ExecutionItem `json:"data"`
	}

	endpoint := protocol.InstanceExecutions(instanceID)
	if query != "" {
		if !strings.HasPrefix(query, "?") {
			query = "?" + query
		}
		endpoint += query
	}

	if err := c.conn.Do(ctx, http.MethodGet, endpoint, nil, &response); err != nil {
		return nil, err
	}

	return response.Data, nil
}

// SignalExecution delivers a signal to a waiting execution through the primary
// execution-scoped signal route. The server resolves execution ownership from
// the durable execution record.
func (c *Client) SignalExecution(ctx context.Context, executionID, signalName string, req protocol.SignalDeliveryRequest) (protocol.SignalDeliveryResponse, error) {
	if executionID == "" {
		return protocol.SignalDeliveryResponse{}, fmt.Errorf("execution ID is required")
	}
	if signalName == "" {
		return protocol.SignalDeliveryResponse{}, fmt.Errorf("signal name is required")
	}

	var response struct {
		Data protocol.SignalDeliveryResponse `json:"data"`
	}

	endpoint := protocol.ExecutionSignal(executionID, signalName)
	if err := c.conn.Do(ctx, http.MethodPost, endpoint, req, &response); err != nil {
		return protocol.SignalDeliveryResponse{}, err
	}

	return response.Data, nil
}

// CancelExecution asks Xiron Engine to stop a running execution and returns the
// execution's state once it is terminal.
//
// The returned status is "cancelled" only if this call is what stopped it. A
// caller that races the runtime's own completion gets an error instead of a
// status, because "I asked to stop something" and "I stopped it" are different
// facts and a client must not conflate them.
func (c *Client) CancelExecution(ctx context.Context, instanceID, executionID, reason string) (protocol.ExecutionItem, error) {
	if instanceID == "" {
		return protocol.ExecutionItem{}, fmt.Errorf("instance ID is required")
	}
	if executionID == "" {
		return protocol.ExecutionItem{}, fmt.Errorf("execution ID is required")
	}

	var response struct {
		Data protocol.ExecutionItem `json:"data"`
	}

	endpoint := protocol.CancelExecution(instanceID, executionID)
	body := protocol.CancelExecutionRequest{Reason: reason}

	if err := c.conn.Do(ctx, http.MethodPost, endpoint, body, &response); err != nil {
		return protocol.ExecutionItem{}, err
	}

	return response.Data, nil
}

func (c *Client) GetInstanceById(ctx context.Context, instanceID string) (protocol.InstanceResponse, error) {
	if instanceID == "" {
		return protocol.InstanceResponse{}, fmt.Errorf("instance ID is required")
	}

	var response struct {
		Data protocol.InstanceResponse `json:"data"`
	}

	endpoint := protocol.InstanceByID(instanceID)

	if err := c.conn.Do(ctx, http.MethodGet, endpoint, nil, &response); err != nil {
		return protocol.InstanceResponse{}, err
	}

	return response.Data, nil
}

// RemoveInstance stops and deletes the instance identified by target, which
// may be an instance ID (inst_*) or a colon-encoded assembly key. Without
// force, the runtime refuses to remove an instance with unfinished executions.
func (c *Client) RemoveInstance(ctx context.Context, target string, force bool) error {
	if target == "" {
		return fmt.Errorf("instance target is required")
	}
	endpoint := protocol.InstanceByID(target)
	if force {
		endpoint += "?force=true"
	}
	return c.conn.Do(ctx, http.MethodDelete, endpoint, nil, nil)
}

// ClearInstances stops and deletes every tracked instance. Without force, the
// runtime refuses to clear while any instance has unfinished executions.
func (c *Client) ClearInstances(ctx context.Context, force bool) error {
	endpoint := protocol.InstancesPath
	if force {
		endpoint += "?force=true"
	}
	return c.conn.Do(ctx, http.MethodDelete, endpoint, nil, nil)
}
