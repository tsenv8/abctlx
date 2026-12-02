package airbyte

import (
	"abctlx/helpers"
	"abctlx/internal/config"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"

	"github.com/kr/pretty"
)

type AirbyteService interface {
	// General
	generateAccessToken() *GenerateAccessTokenResponse
	GetAccessToken() string
	Health() *HealthCheckResponse
	GetClient() AirbyteClient

	//Sources
	// CreateSource(params CreateSourceParams) *CreateSourceResponse
	// UpdateSource(params *UpdateSourceRequest, sourceName string) *UpdateSourceResponse
	// DeleteSource(sourceName string) bool
	// ListSources() *ListSourcesResponse
	// GetSourceId(name string) (*SourceData, error)

	//Destinations
	// CreateDestination(params CreateDestinationRequest) DestinationData
	// UpdateDestination(params UpdateDestinationRequest) DestinationData
	// DeleteDestination(destName string) bool
	// ListDestinations(limit int) ListDestinationResponse
	// GetDestination(destName string) DestinationData

	//Connections
	CreateConnection(params CreateConnectionRequest) ConnectionData
	UpdateConnection(params UpdateConnectionRequest, connectionId string) ConnectionData
	DeleteConnection(connectionName string) bool
	ListConnections(limit *int) ListConnectionResponse
	GetConnection(connectionName string) ConnectionData
	GetConnectionByID(connectionId string) (ConnectionData, []byte, error)
	ListAvailableStreams(sourceId string, destinationId string, ignoreCache bool) ([]AvailableStream, []byte, error)
	UpdateConnectionStreams(connectionId string, streams []json.RawMessage) (ConnectionData, error)
	ListJobs(q JobsQuery) ([]Job, []json.RawMessage, error)

	//Workspace
	ListWorkspaces() *ListWorkspacesResponse
	GetWorkspaceId() *string

	//Resources
	UpdateConnectionResourceRequirement(params *UpdateConnectionResourceRequirementsRequest)
}

type airbyteService struct {
	ctx    context.Context
	client AirbyteClient
}

func NewAirbyteService(ctx context.Context) *airbyteService {
	abClient := NewAirbyteClient(config.Data)
	return &airbyteService{
		ctx:    ctx,
		client: abClient,
	}
}

// Resources
func (s *airbyteService) UpdateConnectionResourceRequirement(params *UpdateConnectionResourceRequirementsRequest) {
	connections := s.ListConnections(nil)
	var conValid bool = false
	for _, con := range connections.Data {
		if con.ConnectionId == params.ConnectionId {
			conValid = true
			break
		}
	}

	if !conValid {
		helpers.Error("Invalid Connector ID", nil)
	}

	if params.MinCpuCores < 1 || params.MaxCpuCores < 1 {
		helpers.Error("Invalid Cpu Core Values", nil)
	}

	if params.MinMemGb < 1 || params.MaxMemGb < 1 {
		helpers.Error("Invalid Memory Values", nil)
	}

	maxMemoryMbStr := strconv.Itoa(params.MaxMemGb*1024) + "Mi"
	minMemoryMbStr := strconv.Itoa(params.MinMemGb*1024) + "Mi"

	resourceRequirements := ResourceRequirements{
		CPULimit:      strconv.Itoa(params.MaxCpuCores),
		CPURequest:    strconv.Itoa(params.MinCpuCores),
		MemoryLimit:   maxMemoryMbStr,
		MemoryRequest: minMemoryMbStr,
	}

	jsonBytes, err := json.Marshal(resourceRequirements)
	if err != nil {
		helpers.Error("JSON Encoding Error", err)
	}

	jsonResources := string(jsonBytes)
	podName := "airbyte-db-0"
	kubeConfig := s.client.GetConfig().Kubeconfig
	namespace := s.client.GetConfig().Namespace
	databaseName := "db-airbyte"
	table := "connection"

	sqlQuery := fmt.Sprintf("UPDATE %s SET resource_requirements = '%s' WHERE id = '%s';",
		table, jsonResources, params.ConnectionId)

	args := []string{
		"--kubeconfig=" + kubeConfig,
		"--namespace=" + namespace,
		"exec", podName,
		"--",
		"psql", "-U", "airbyte", "-d", databaseName, "-c", sqlQuery,
	}

	helpers.Log("COMMAND", fmt.Sprintf("Executing update for connection %s... \n", params.ConnectionId))
	helpers.Log("COMMAND", fmt.Sprintf("Query: %s ", sqlQuery))
	helpers.Log("COMMAND", fmt.Sprintf("Args: %s", args))

	cmd := exec.Command("kubectl", args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		helpers.Error(string(output), err)
	}

	fmt.Printf("Success:\n%s\n", string(output))
}

// Connections
func (s *airbyteService) GetConnection(connectionName string) ConnectionData {
	connections := s.ListConnections(nil)
	var targetConnection ConnectionData
	for _, connection := range connections.Data {
		if connection.Name == connectionName {
			targetConnection = connection
			break
		}
	}

	pretty.Print(targetConnection)
	return targetConnection
}

// GetConnectionByID reads one connection directly. The raw body is returned too,
// so callers can show what the API really sent.
func (s *airbyteService) GetConnectionByID(connectionId string) (ConnectionData, []byte, error) {
	var response ConnectionData
	token := s.GetAccessToken()
	res, err := s.client.Request(s.ctx, http.MethodGet, CONNECTION_ENDPOINT+"/"+connectionId, nil, &token)
	if err != nil {
		return response, nil, err
	}
	if err := json.Unmarshal(res.Body, &response); err != nil {
		return response, res.Body, err
	}
	return response, res.Body, nil
}

// ListAvailableStreams returns the streams the source offers for a connection's
// source and destination, plus the raw body.
func (s *airbyteService) ListAvailableStreams(sourceId string, destinationId string, ignoreCache bool) ([]AvailableStream, []byte, error) {
	var response []AvailableStream
	token := s.GetAccessToken()
	endpoint := STREAMS_ENDPOINT + "?sourceId=" + url.QueryEscape(sourceId) + "&destinationId=" + url.QueryEscape(destinationId)
	if ignoreCache {
		endpoint += "&ignoreCache=true"
	}
	res, err := s.client.Request(s.ctx, http.MethodGet, endpoint, nil, &token)
	if err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(res.Body, &response); err != nil {
		return nil, res.Body, err
	}
	return response, res.Body, nil
}

// UpdateConnectionStreams replaces the stream list of a connection and touches
// nothing else (schedule and the other fields are omitted from the PATCH).
func (s *airbyteService) UpdateConnectionStreams(connectionId string, streams []json.RawMessage) (ConnectionData, error) {
	var response ConnectionData
	token := s.GetAccessToken()
	body := UpdateConnectionRequest{Configurations: &StreamConfigurations{Streams: streams}}
	res, err := s.client.Request(s.ctx, http.MethodPatch, CONNECTION_ENDPOINT+"/"+connectionId, body, &token)
	if err != nil {
		return response, err
	}
	err = json.Unmarshal(res.Body, &response)
	return response, err
}

func (s *airbyteService) ListConnections(limit *int) ListConnectionResponse {
	var response ListConnectionResponse
	var endpoint string
	token := s.GetAccessToken()

	if limit != nil {
		endpoint = CONNECTION_ENDPOINT + "?limit=" + strconv.Itoa(*limit)
	} else {
		endpoint = CONNECTION_ENDPOINT
	}

	res, err := s.client.Request(
		s.ctx,
		http.MethodGet,
		endpoint,
		nil,
		&token,
	)
	if err != nil {
		helpers.Error("List Connections Request Failed", err)
	}

	err = json.Unmarshal(res.Body, &response)
	if err != nil {
		helpers.Error("List Connections JSON Unmarshal Failed", err)
	}

	return response
}

func (s *airbyteService) DeleteConnection(connectionName string) bool {
	token := s.GetAccessToken()
	req, err := s.client.Request(
		s.ctx,
		http.MethodDelete,
		CONNECTION_ENDPOINT,
		nil,
		&token,
	)
	if err != nil {
		helpers.Error("Delete Connection Request Failed", err)
	}

	if req.Status >= http.StatusBadRequest {
		return false
	}

	return true
}

func (s *airbyteService) UpdateConnection(params UpdateConnectionRequest, connectionId string) ConnectionData {
	var response ConnectionData
	token := s.GetAccessToken()
	req, err := s.client.Request(
		s.ctx,
		http.MethodPatch,
		CONNECTION_ENDPOINT+"/"+connectionId,
		params,
		&token,
	)

	if err != nil {
		helpers.Error("Update Connection Request Failed", err)
	}

	err = json.Unmarshal(req.Body, &response)
	if err != nil {
		helpers.Error("Update Connection JSON Unmarshal Failed", err)
	}

	return response
}

func (s *airbyteService) CreateConnection(params CreateConnectionRequest) ConnectionData {
	var response ConnectionData
	token := s.GetAccessToken()

	s.buildCreateConnectionRequest(&params)

	req, err := s.client.Request(
		s.ctx,
		http.MethodPost,
		CONNECTION_ENDPOINT,
		&params.Body,
		&token,
	)

	if err != nil {
		helpers.Error("Create Connection Request Failed", err)
	}

	err = json.Unmarshal(req.Body, &response)
	if err != nil {
		helpers.Error("Create Connection JSON Unmarshal Failed", err)
	}

	return response
}

func (s *airbyteService) buildCreateConnectionRequest(params *CreateConnectionRequest) *CreateConnectionRequest {
	//stream configuration
	// params.Configurations = StreamConfigurations{
	// 	// streams: [

	// 	// ]
	// }
	params.Body.SourceId = params.Flags.SourceId
	params.Body.DestinationId = params.Flags.DestId
	params.Body.Schedule = ConnectionScheduleParameter{
		Type: SCHEDULE_TYPE_MANUAL,
	}

	params.Body.Residency = DATA_RESIDENCY_AUTO
	params.Body.NamespaceDefinition = NAMESPACE_DEFINITION_SOURCE
	params.Body.NonBreakingSchemaUpdatesBehavior = NONBREAKING_SCHEMA_BEHAVIOR_IGNORE
	params.Body.Status = CON_STATUS_ACTIVE
	return params
}

// Destinations

// func (s *airbyteService) UpdateDestination(flags UpdateDestinationFlags) DestinationData {
// 	var response DestinationData
// 	token := s.GetAccessToken()
// 	dest := s.GetDestination(flags.DestName)

// 	if dest.DestinationId == "" {
// 		helpers.Error("Update Destination Request Failed", nil)
// 		// NewAirbyteError(REQUEST_FAIL, "Update Destination", fmt.Errorf("No Destination Object Found")).Print()
// 	}

// 	// if flags.Host != "" {
// 	// 	config.Host = flags.Host
// 	// }

// 	// if flags.Port != "" {
// 	// 	config.Port = flags.Port
// 	// }

// 	// if flags.Database != "" {
// 	// 	config.Database = flags.Database
// 	// }

// 	// if flags.Username != "" {
// 	// 	config.Username = flags.Username
// 	// }

// 	// if flags.Username != "" {
// 	// 	config.Password = flags.Password
// 	// }

// 	config := DestinationConfigurationParameter{
// 		Host:     "",
// 		Port:     "",
// 		Database: "",
// 		Username: "",
// 		Password: "",
// 	}

// 	updateDestReq := UpdateDestinationRequest{
// 		Name:          flags.Name,
// 		Configuration: &config,
// 	}

// 	req, err := s.client.Request(
// 		s.ctx,
// 		http.MethodPatch,
// 		DESTINATION_ENDPOINT+dest.DestinationId,
// 		updateDestReq,
// 		&token,
// 	)

// 	if err != nil {
// 		helpers.Error("Update Destination Request Failed", err)
// 	}

// 	err = json.Unmarshal(req.Body, &response)
// 	if err != nil {
// 		helpers.Error("Update Destination JSON Unmarshal Failed", err)
// 	}

// 	return response
// }

// func (s *airbyteService) DeleteDestination(destName string) bool {
// 	destination := s.GetDestination(destName)
// 	token := s.GetAccessToken()
// 	res, err := s.client.Request(
// 		s.ctx,
// 		http.MethodDelete,
// 		DESTINATION_ENDPOINT+"/"+destination.DestinationId,
// 		nil,
// 		&token,
// 	)
// 	if err != nil {
// 		helpers.Error("Delete Destination Request Failed", err)
// 	}

// 	if res.Status >= http.StatusBadRequest {
// 		return false
// 	}

// 	return true
// }

// func (s *airbyteService) CreateDestination(flags CreateDestinationFlags) DestinationData {
// 	var response DestinationData
// 	var config DestinationConfigurationParameter
// 	token := s.GetAccessToken()
// 	workspaceId := s.GetWorkspaceId()

// 	if flags.ConfigType == "clickhouse" {
// 		config = DestinationConfigurationParameter{
// 			Host:     "localhost",
// 			Port:     "8123",
// 			Database: "chdb",
// 			Username: "default",
// 			Protocol: "http",
// 			Password: "1",
// 			TunnelMethod: TunnelMethodParameter{
// 				TunnelMethod: "NO_TUNNEL",
// 			},
// 			DestinationType: "clickhouse",
// 		}
// 	} else {
// 		helpers.Error("Create Destination Request Failed", fmt.Errorf("Failed to create config for %s", flags.Name))
// 	}

// 	createDestReq := CreateDestinationRequest{
// 		Name:          flags.Name,
// 		WorkspaceId:   *workspaceId,
// 		Configuration: config,
// 	}

// 	req, err := s.client.Request(
// 		s.ctx,
// 		http.MethodPost,
// 		DESTINATION_ENDPOINT,
// 		createDestReq,
// 		&token,
// 	)

// 	if err != nil {
// 		helpers.Error("Create Destination Request Failed", err)
// 	}

// 	err = json.Unmarshal(req.Body, &response)
// 	if err != nil {
// 		helpers.Error("Create Destination JSON Unmarshal Failed", err)
// 	}

// 	return response
// }

// func (s *airbyteService) GetDestination(destName string) DestinationData {
// 	destinations := s.ListDestinations(nil)
// 	var targetDestination DestinationData
// 	for _, destination := range destinations.Data {
// 		if destination.Name == destName {
// 			targetDestination = destination
// 			break
// 		}
// 	}

// 	pretty.Print(targetDestination)
// 	return targetDestination
// }

// func (s *airbyteService) ListDestinations(limit *int) ListDestinationResponse {
// 	var response ListDestinationResponse
// 	var finalEndpoint string
// 	token := s.GetAccessToken()

// 	if limit != nil {
// 		finalEndpoint = DESTINATION_ENDPOINT + "?limit=" + strconv.Itoa(*limit)
// 	} else {
// 		finalEndpoint = DESTINATION_ENDPOINT
// 	}

// 	req, err := s.client.Request(
// 		s.ctx,
// 		http.MethodGet,
// 		finalEndpoint,
// 		nil,
// 		&token,
// 	)
// 	if err != nil {
// 		helpers.Error("List Destinations Request Failed", err)
// 		// NewAirbyteError(REQUEST_FAIL, "List Destinations", err).Print()
// 	}

// 	err = json.Unmarshal(req.Body, &response)
// 	if err != nil {
// 		helpers.Error("JSON Unmarshal Failed", err)
// 	}

// 	return response
// }

func (s *airbyteService) GetWorkspaceId() *string {
	return &s.ListWorkspaces().Data[0].WorkspaceId
}

func (s *airbyteService) ListWorkspaces() *ListWorkspacesResponse {
	var response ListWorkspacesResponse
	token := s.GetAccessToken()
	res, err := s.client.Request(
		s.ctx,
		http.MethodGet,
		LIST_WORKSPACES_ENDPOINT,
		nil,
		&token,
	)
	if err != nil {
		helpers.Error("List Workspaces Request Failed", err)
	}

	err = json.Unmarshal(res.Body, &response)
	if err != nil {
		helpers.Error("List Workspaces JSON Unmarshal Failed", err)
	}

	return &response
}

// func (s *airbyteService) CreateSource(params CreateSourceParams) *CreateSourceResponse {
// 	var response CreateSourceResponse
// 	workspaceId := s.GetWorkspaceId()
// 	token := s.GetAccessToken()

// 	cdcReplicationMethod := CDCReplicationMethodParameter{
// 		Method:          "CDC",
// 		Plugin:          "pgoutput",
// 		ReplicationSlot: params.ReplicationSlot,
// 		Publication:     params.PublicationName,
// 	}

// 	sourcePostgresConf := PostgresConfigurationParameter{
// 		SourceType: "postgres",
// 		Host:       params.HostName,
// 		Port:       params.Port,
// 		Database:   params.DBName,
// 		Schemas:    params.Schemas,
// 		Username:   params.Username,
// 		Password:   params.Password,
// 		SSlMode: &SSLModeParameter{
// 			Mode: "disable",
// 		},
// 		ReplicationMethod: cdcReplicationMethod,
// 		TunnelMethod: TunnelMethodParameter{
// 			TunnelMethod: "NO_TUNNEL",
// 		},
// 	}

// 	requestBody := CreateSourceRequest{
// 		Name:          params.Name,
// 		WorkspaceId:   *workspaceId,
// 		Configuration: sourcePostgresConf,
// 	}

// 	res, err := s.client.Request(
// 		s.ctx,
// 		http.MethodPost,
// 		SOURCES_ENDPOINT,
// 		requestBody,
// 		&token,
// 	)

// 	if err != nil {
// 		helpers.Error("Create Source Request Failed", err)
// 	}

// 	err = json.Unmarshal(res.Body, &response)
// 	if err != nil {
// 		helpers.Error("Create Source JSON Unmarshal Failed", err)
// 	}

// 	return &response
// }

// func (s *airbyteService) UpdateSource(params *UpdateSourceRequest, sourceName string) *UpdateSourceResponse {
// 	response := UpdateSourceResponse{}
// 	token := s.GetAccessToken()
// 	source, err := s.GetSourceId(sourceName)

// 	if err != nil {
// 		helpers.Error("Source Not Found", err)
// 	}

// 	if source.SourceId == "" {
// 		helpers.Error("Source Not Found", err)
// 	}

// 	pretty.Print(params)
// 	req, err := s.client.Request(
// 		s.ctx,
// 		http.MethodPatch,
// 		SOURCES_ENDPOINT+"/"+*&source.SourceId,
// 		params,
// 		&token,
// 	)

// 	if err != nil {
// 		helpers.Error("Update Source Request Failed", err)
// 	}

// 	err = json.Unmarshal(req.Body, &response)
// 	if err != nil {
// 		helpers.Error("Update Source JSON Unmarshal Failed", err)
// 	}

// 	return &response
// }

// func (s *airbyteService) DeleteSource(sourceName string) bool {
// 	token := s.GetAccessToken()
// 	source, err := s.GetSourceId(sourceName)
// 	if err != nil {
// 		helpers.Error("Get Source Id Request Failed", err)
// 	}

// 	req, err := s.client.Request(
// 		s.ctx,
// 		http.MethodDelete,
// 		SOURCES_ENDPOINT+"/"+*&source.SourceId,
// 		nil,
// 		&token,
// 	)

// 	if err != nil {
// 		helpers.Error("Delete Source Request Failed", err)
// 	}

// 	if req.Status >= 400 {
// 		return false
// 	}

// 	return true
// }

// func (s *airbyteService) ListSources() *ListSourcesResponse {
// 	var response ListSourcesResponse
// 	token := s.GetAccessToken()

// 	req, err := s.client.Request(
// 		s.ctx,
// 		http.MethodGet,
// 		SOURCES_ENDPOINT,
// 		nil,
// 		&token,
// 	)

// 	if err != nil {
// 		helpers.Error("List Sources Request Failed", err)
// 	}

// 	if req == nil {
// 		helpers.Error("List Sources Request Failed", err)
// 	}

// 	err = json.Unmarshal(req.Body, &response)
// 	if err != nil {
// 		helpers.Error("List Sources Unmarshal Failed", err)
// 	}

// 	return &response
// }

func (s *airbyteService) Health() *HealthCheckResponse {
	_, err := s.client.Request(
		s.ctx,
		http.MethodGet,
		HEALTH_CHECK_ENDPOINT,
		nil,
		nil,
	)

	if err != nil {
		return &HealthCheckResponse{
			Status: false,
		}
	}

	return &HealthCheckResponse{
		Status: true,
	}
}

func (s *airbyteService) GetClient() AirbyteClient {
	return s.client
}

func (s *airbyteService) generateAccessToken() *GenerateAccessTokenResponse {
	var response GenerateAccessTokenResponse
	cfg := s.client.GetConfig()
	secret, err := config.ClientSecret()
	if err != nil {
		helpers.Error("Client Secret Unavailable", err)
	}
	tokenRequest := GenerateAccessTokenRequest{
		ClientId:  cfg.ClientId,
		ClientKey: secret,
	}

	res, err := s.client.Request(
		s.ctx,
		http.MethodPost,
		GENERATE_ACCESS_TOKEN_ENDPOINT,
		tokenRequest,
		nil,
	)

	if err != nil {
		helpers.Error("Generate Access Token Request Failed", err)
		// NewAirbyteError(REQUEST_FAIL, "Generate Access Token", err).Print()
	}

	err = json.Unmarshal(res.Body, &response)
	if err != nil {
		helpers.Error("Generate Access Token Unmarshal Failed", err)
	}

	return &response
}

func (s *airbyteService) GetAccessToken() string {
	res := s.generateAccessToken()
	s.client.SetToken(res.AccessToken)
	return s.client.GetToken()
}

// func (s *airbyteService) GetSourceId(name string) (*SourceData, error) {
// 	sources := s.ListSources()
// 	var targetSource SourceData
// 	var sourceId *string

// 	for _, source := range sources.Data {
// 		if source.Name == name {
// 			targetSource = source
// 			break
// 		}
// 	}

// 	if sourceId == nil {
// 		return nil, fmt.Errorf("Source ID not found.")
// 	}

// 	pretty.Print(targetSource)

// 	return &targetSource, nil
// }
