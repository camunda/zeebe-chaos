// Copyright 2023 Camunda Services GmbH
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/camunda/zeebe-chaos/go-chaos/internal"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/util/wait"
)

func AddClusterCommands(rootCmd *cobra.Command, flags *Flags) {
	clusterCommand := &cobra.Command{
		Use:   "cluster",
		Short: "Interact with the Cluster API",
		Long:  "Can be used to query cluster topology and to request dynamic scaling",
	}
	statusCommand := &cobra.Command{
		Use:   "status",
		Short: "Queries the current cluster topology",
		RunE: func(cmd *cobra.Command, args []string) error {
			return printCurrentTopology(flags)
		},
	}
	waitCommand := &cobra.Command{
		Use:   "wait",
		Short: "Waits for a topology change to complete",
		RunE: func(cmd *cobra.Command, args []string) error {
			return portForwardAndWaitForChange(flags)
		},
	}
	scaleCommand := &cobra.Command{
		Use:   "scale",
		Short: "Scales the cluster to the given size",
		RunE: func(cmd *cobra.Command, args []string) error {
			return scaleCluster(flags)
		},
	}
	forceFailoverCommand := &cobra.Command{
		Use:   "forceFailover",
		Short: "Force scale down the cluster",
		RunE: func(cmd *cobra.Command, args []string) error {
			return forceFailover(flags)
		},
	}

	rootCmd.AddCommand(clusterCommand)
	clusterCommand.AddCommand(statusCommand)
	clusterCommand.AddCommand(waitCommand)
	clusterCommand.AddCommand(forceFailoverCommand)
	waitCommand.Flags().Int64Var(&flags.changeId, "changeId", 0, "The id of the change to wait for")
	clusterCommand.AddCommand(scaleCommand)
	scaleCommand.Flags().IntVar(&flags.brokers, "brokers", 0, "The amount of brokers to scale to")
	scaleCommand.Flags().Int32Var(&flags.replicationFactor, "replicationFactor", -1, "The new replication factor")
	scaleCommand.Flags().Int32Var(&flags.partitionCount, "partitionCount", -1, "The number of partitions to scale to")
	scaleCommand.MarkFlagsOneRequired("brokers", "partitionCount", "replicationFactor")
	forceFailoverCommand.Flags().Int32Var(&flags.regions, "regions", 1, "The number of regions in the cluster")
	forceFailoverCommand.Flags().Int32Var(&flags.regionId, "regionId", 0, "The id of the region to failover to")
	forceFailoverCommand.Flags().IntVar(&flags.brokers, "brokers", -1, "The number of brokers")
	forceFailoverCommand.MarkFlagRequired("brokers")
	forceFailoverCommand.MarkFlagRequired("regions")
	forceFailoverCommand.MarkFlagRequired("regionId")
}

func scaleCluster(flags *Flags) error {
	k8Client, err := createK8ClientWithFlags(flags)
	ensureNoError(err)

	actuator, closePortForward := k8Client.MustActuatorPortForward()
	defer closePortForward()
	currentTopology, err := QueryTopology(actuator)
	ensureNoError(err)
	if currentTopology.PendingChange != nil {
		return fmt.Errorf("cluster is already scaling")
	}

	err = k8Client.PauseReconciliation()
	if err != nil {
		return err
	}

	if flags.brokers > 0 && len(currentTopology.Brokers) > flags.brokers {
		_, err = scaleDownBrokers(k8Client, actuator, flags.brokers, flags.replicationFactor)
	} else if len(currentTopology.Brokers) < flags.brokers {
		_, err = scaleUpBrokers(k8Client, actuator, flags.brokers, flags.partitionCount, flags.replicationFactor)
	} else if currentTopology.partitionCount() <= flags.partitionCount || (flags.replicationFactor > 0 && flags.partitionCount <= 0) {
		_, err = scalePartitions(k8Client, actuator, flags.partitionCount, flags.replicationFactor)
	} else if currentTopology.partitionCount() >= flags.partitionCount {
		internal.LogInfo("Cannot scale down to %d or it's the same number of partitions", flags.partitionCount)
	} else {
		internal.LogInfo("cluster is already at size %d", flags.brokers)
		return nil
	}
	ensureNoError(err)

	return nil
}

func scalePartitions(k8Client internal.K8Client, actuator internal.Actuator, partitionCount int32, replicationFactor int32) (*ChangeResponse, error) {
	changeResponse, err := sendScaleRequest(actuator, nil, partitionCount, false, replicationFactor)
	ensureNoError(err)
	return changeResponse, nil
}

func scaleUpBrokers(k8Client internal.K8Client, actuator internal.Actuator, brokers int, partitionCount int32, replicationFactor int32) (*ChangeResponse, error) {
	changeResponse, err := requestBrokerScaling(actuator, brokers, partitionCount, replicationFactor)
	ensureNoError(err)
	_, err = k8Client.ScaleZeebeCluster(brokers)
	ensureNoError(err)
	timeout := time.Minute * 5
	err = waitForChange(actuator, changeResponse.ChangeId, timeout)
	return changeResponse, nil
}

func scaleDownBrokers(k8Client internal.K8Client, actuator internal.Actuator, brokers int, replicationFactor int32) (*ChangeResponse, error) {
	changeResponse, err := requestBrokerScaling(actuator, brokers, 0, replicationFactor)
	ensureNoError(err)

	// Wait for brokers to leave before scaling down
	timeout := time.Minute * 25
	err = waitForChange(actuator, changeResponse.ChangeId, timeout)
	ensureNoError(err)
	_, err = k8Client.ScaleZeebeCluster(brokers)

	ensureNoError(err)
	return changeResponse, nil
}

func requestBrokerScaling(actuator internal.Actuator, brokers int, partitionCount int32, replicationFactor int32) (*ChangeResponse, error) {
	brokerIds := make([]int32, brokers)
	for i := 0; i < brokers; i++ {
		brokerIds[i] = int32(i)
	}
	return sendScaleRequest(actuator, brokerIds, partitionCount, false, replicationFactor)
}

func sendScaleRequest(actuator internal.Actuator, brokerIds []int32, partitionCount int32, force bool, replicationFactor int32) (*ChangeResponse, error) {
	req := &ClusterPatchRequest{}
	if force {
		req = req.withBrokersToRemove(brokerIds)
	} else {
		req = req.withBrokers(brokerIds)
	}
	req = req.withPartitions(partitionCount, replicationFactor)

	changeResponse, err := sendPatchCluster(actuator, force, *req)
	if err == nil {
		return changeResponse, err
	}

	// if it failed due to 405, fall back
	var statErr *httpStatusError
	if errors.As(err, &statErr) && statErr.StatusCode == http.StatusMethodNotAllowed {
		internal.LogInfo("PATCH endpoint not supported (<8.6?), falling back to legacy endpoint…")
		return sendScaleRequestLegacy(actuator, brokerIds, force, replicationFactor)
	}

	return nil, err
}

func sendPatchCluster(actuator internal.Actuator, force bool, clusterRequest ClusterPatchRequest) (*ChangeResponse, error) {
	forceParam := "false"
	if force {
		forceParam = "true"
	}
	path := fmt.Sprintf("/cluster?force=%s", forceParam)
	requestBody, err := json.Marshal(clusterRequest)
	if err != nil {
		return nil, err
	}
	internal.LogInfo("Requesting scaling %s with input %s \n", path, string(requestBody))
	resp, err := actuator.Do("PATCH", path, "application/json", requestBody)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	internal.LogInfo("Response body %s", string(body))
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return nil, &httpStatusError{StatusCode: resp.StatusCode}
	}

	var changeResponse ChangeResponse
	err = json.Unmarshal(body, &changeResponse)
	if err != nil {
		return nil, err
	}
	return &changeResponse, nil
}

// sendScaleRequestLegacy implements the old behavior:
//
//	POST http://…/actuator/cluster/brokers?force=…&replicationFactor=…
//	with a JSON body of brokerIds to support 8.5 chaos tests
func sendScaleRequestLegacy(actuator internal.Actuator, brokerIds []int32, force bool, replicationFactor int32) (*ChangeResponse, error) {
	forceParam := "false"
	if force {
		forceParam = "true"
	}
	path := fmt.Sprintf("/cluster/brokers?force=%s", forceParam)
	if replicationFactor > 0 {
		path = path + fmt.Sprintf("&replicationFactor=%d", replicationFactor)
	}
	request, err := json.Marshal(brokerIds)
	if err != nil {
		return nil, err
	}
	internal.LogInfo("Requesting scaling %s with input  %s", path, request)
	resp, err := actuator.Do("POST", path, "application/json", request)
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, fmt.Errorf("received nil response from server")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return nil, fmt.Errorf("scaling failed with code %d", resp.StatusCode)
	}

	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	response, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var changeResponse ChangeResponse
	err = json.Unmarshal(response, &changeResponse)
	if err != nil {
		return nil, err
	}
	return &changeResponse, nil
}

func printCurrentTopology(flags *Flags) error {
	k8Client, err := createK8ClientWithFlags(flags)
	if err != nil {
		panic(err)
	}

	actuator, closePortForward := k8Client.MustActuatorPortForward()
	defer closePortForward()

	topology, err := QueryTopology(actuator)
	if err != nil {
		return err
	}
	formatted, err := json.MarshalIndent(topology, "", "  ")
	if err != nil {
		return err
	}
	internal.LogInfo("Current topology: %s", string(formatted))
	return nil
}

func portForwardAndWaitForChange(flags *Flags) error {
	k8Client, err := createK8ClientWithFlags(flags)
	if err != nil {
		panic(err)
	}

	actuator, closePortForward := k8Client.MustActuatorPortForward()
	defer closePortForward()

	// Allow enough time for large Raft snapshot transfers during data-loss recovery.
	// Retries and a longer overall budget can be configured in the chaos experiment description.
	timeout := time.Minute * 15
	return waitForChange(actuator, flags.changeId, timeout)
}

func waitForChange(actuator internal.Actuator, changeId int64, timeout time.Duration) error {
	return waitForChangeWith(func() (*CurrentTopology, error) { return QueryTopology(actuator) }, changeId, timeout, time.Second*5)
}

// waitForChangeWith polls the topology until the change reaches a final state or the timeout elapses.
// A failing query (e.g. the gateway pod we are port-forwarded to is briefly unavailable) is retried
// after the same interval as a successful one and does not shorten the time budget.
func waitForChangeWith(queryTopology func() (*CurrentTopology, error), changeId int64, timeout time.Duration, interval time.Duration) error {
	var lastQueryErr error
	iteration := 0
	err := wait.PollUntilContextTimeout(context.TODO(), interval, timeout, true, func(_ context.Context) (bool, error) {
		iteration++
		topology, err := queryTopology()
		if err != nil {
			lastQueryErr = err
			internal.LogInfo("Failed to query topology: %s", err)
		} else {
			lastQueryErr = nil
			if changeId <= 0 {
				if topology.PendingChange != nil {
					changeId = topology.PendingChange.Id
				} else if topology.LastChange != nil {
					changeId = topology.LastChange.Id
				} else {
					internal.LogInfo("No change exists")
					return true, nil
				}
			}
			changeStatus := describeChangeStatus(topology, int64(changeId))
			switch changeStatus {
			case ChangeStatusCompleted:
				internal.LogInfo("Change %d completed successfully", changeId)
				return true, nil
			case ChangeStatusFailed:
				internal.LogInfo("Change %d failed with status %s", changeId, topology.LastChange.Status)
				return false, fmt.Errorf("change %d failed with status %s", changeId, topology.LastChange.Status)
			case ChangeStatusOutdated:
				internal.LogInfo("Change %d is outdated but was most likely completed successfully, latest change is %d", changeId, topology.LastChange.Id)
				return true, nil
			case ChangeStatusPending:
				competed := len(topology.PendingChange.Completed)
				pending := len(topology.PendingChange.Pending)
				total := competed + pending
				internal.LogInfo("Change %d is %s with %d/%d operations complete", changeId, topology.PendingChange.Status, competed, total)
			case ChangeStatusUnknown:
				internal.LogInfo("Change %d not yet started", changeId)
			}
		}

		internal.LogVerbose("Waiting %s before checking again. Iteration %d", interval, iteration)
		return false, nil
	})
	if wait.Interrupted(err) {
		if lastQueryErr != nil {
			return fmt.Errorf("change %d did not complete within %s, the last topology query failed: %w", changeId, timeout, lastQueryErr)
		}
		return fmt.Errorf("change %d did not complete within %s", changeId, timeout)
	}
	return err
}

type failoverStep string

const (
	// failoverStepDone means there are no brokers left in other regions and nothing is changing. This is
	// the state a previous (possibly unconfirmed) attempt leaves behind, so retrying must succeed.
	failoverStepDone failoverStep = "DONE"
	// failoverStepWaitForPendingChange means a configuration change is in flight, e.g. the failover of a
	// previous attempt. We wait for it and decide again.
	failoverStepWaitForPendingChange failoverStep = "WAIT_FOR_PENDING_CHANGE"
	// failoverStepForceRemove means the cluster is in the expected pre-failover state.
	failoverStepForceRemove failoverStep = "FORCE_REMOVE"
	// failoverStepWaitForBrokers means the cluster is neither failed over nor complete yet.
	failoverStepWaitForBrokers failoverStep = "WAIT_FOR_BROKERS"
)

func nextFailoverStep(topology *CurrentTopology, flags *Flags) failoverStep {
	if topology.PendingChange != nil {
		return failoverStepWaitForPendingChange
	}
	// An empty topology is a gateway that has not seen its cluster yet, not a finished failover.
	if len(topology.Brokers) > 0 && len(getBrokersInOtherRegions(topology, flags.regions, flags.regionId)) == 0 {
		return failoverStepDone
	}
	if len(topology.Brokers) == flags.brokers {
		return failoverStepForceRemove
	}
	return failoverStepWaitForBrokers
}

func forceFailover(flags *Flags) error {
	k8Client, err := createK8ClientWithFlags(flags)
	ensureNoError(err)

	actuator, closePortForward := k8Client.MustActuatorPortForward()
	defer closePortForward()

	timeout := time.Minute * 5
	interval := time.Second * 5
	var lastQueryErr error

	err = wait.PollUntilContextTimeout(context.TODO(), interval, timeout, true, func(ctx context.Context) (bool, error) {
		topology, err := QueryTopology(actuator)
		if err != nil {
			lastQueryErr = err
			internal.LogInfo("Failed to query topology: %s", err)
			return false, nil
		}
		lastQueryErr = nil
		switch nextFailoverStep(topology, flags) {
		case failoverStepDone:
			internal.LogInfo("No brokers outside region %d left in the cluster, failover is already done", flags.regionId)
			return true, nil
		case failoverStepWaitForPendingChange:
			internal.LogInfo("Cluster is already changing, waiting for change %d to complete", topology.PendingChange.Id)
			// The pending change shares the overall budget instead of getting a fresh timeout.
			deadline, _ := ctx.Deadline()
			ensureNoError(waitForChange(actuator, topology.PendingChange.Id, time.Until(deadline)))
		case failoverStepForceRemove:
			brokersToRemove := getBrokersInOtherRegions(topology, flags.regions, flags.regionId)
			changeResponse, err := sendScaleRequest(actuator, brokersToRemove, 0, true, -1)
			ensureNoError(err)

			ensureNoError(waitForChange(actuator, changeResponse.ChangeId, timeout))
			return true, nil
		case failoverStepWaitForBrokers:
			internal.LogInfo("Waiting for %d brokers in topology, found %d", flags.brokers, len(topology.Brokers))
		}
		return false, nil
	})
	if wait.Interrupted(err) {
		if lastQueryErr != nil {
			return fmt.Errorf("timeout waiting for %d brokers in topology, the last topology query failed: %w", flags.brokers, lastQueryErr)
		}
		return fmt.Errorf("timeout waiting for %d brokers in topology", flags.brokers)
	}
	return err
}

func getBrokersInOtherRegions(topology *CurrentTopology, regions int32, regionId int32) []int32 {
	brokersInOtherRegions := make([]int32, 0)
	for _, b := range topology.Brokers {
		if b.Id%regions != regionId {
			brokersInOtherRegions = append(brokersInOtherRegions, b.Id)
		}
	}

	return brokersInOtherRegions
}

type ChangeStatus string

const (
	ChangeStatusOutdated  ChangeStatus = "OUTDATED"
	ChangeStatusCompleted ChangeStatus = "COMPLETED"
	ChangeStatusFailed    ChangeStatus = "FAILED"
	ChangeStatusPending   ChangeStatus = "PENDING"
	ChangeStatusUnknown   ChangeStatus = "UNKNOWN"
)

func describeChangeStatus(topology *CurrentTopology, changeId int64) ChangeStatus {
	if topology.LastChange != nil && topology.LastChange.Id == changeId {
		if topology.LastChange.Status == "COMPLETED" {
			return ChangeStatusCompleted
		} else {
			return ChangeStatusFailed
		}
	} else if topology.LastChange != nil && topology.LastChange.Id > changeId {
		return ChangeStatusOutdated
	} else if topology.PendingChange != nil && topology.PendingChange.Id == changeId {
		return ChangeStatusPending
	} else {
		return ChangeStatusUnknown
	}
}

func QueryTopology(actuator internal.Actuator) (*CurrentTopology, error) {
	resp, err := actuator.Do("GET", "/cluster", "", nil)
	if err != nil {
		return nil, err
	}
	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("expected status code 200 but got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var topology CurrentTopology
	err = json.Unmarshal(body, &topology)
	if err != nil {
		return nil, err
	}
	return &topology, nil
}

type ChangeResponse struct {
	ChangeId         int64
	CurrentTopology  []BrokerState
	PlannedChanges   []Operation
	ExpectedTopology []BrokerState
}

type CurrentTopology struct {
	Version       int32
	ClusterId     string
	Brokers       []BrokerState
	LastChange    *LastChange
	PendingChange *TopologyChange
	Routing       *RoutingState
}

func (topology *CurrentTopology) partitionCount() int32 {
	partitionCount := int32(0)

	for _, broker := range topology.Brokers {
		for _, partition := range broker.Partitions {
			partitionCount = max(partitionCount, partition.Id)
		}
	}
	return partitionCount
}

type BrokerState struct {
	Id         int32
	State      string
	Version    int64
	Partitions []PartitionState
}

type PartitionState struct {
	Id       int32
	State    string
	Priority int32
}

type LastChange struct {
	Id     int64
	Status string
}

type TopologyChange struct {
	Id              int64
	Status          string
	InternalVersion int64
	Completed       []Operation
	Pending         []Operation
}

type Operation struct {
	Operation   string
	BrokerId    int32
	PartitionId int32
	Priority    int32
}

type ClusterPatchRequest struct {
	Brokers    *ClusterPatchRequestBroker    `json:"brokers"`
	Partitions *ClusterPatchRequestPartition `json:"partitions"`
}

func (req *ClusterPatchRequest) withBrokers(brokerIds []int32) *ClusterPatchRequest {
	if brokerIds != nil && len(brokerIds) > 0 {
		req.Brokers = &ClusterPatchRequestBroker{Count: int32(len(brokerIds))}
	}
	return req
}

func (req *ClusterPatchRequest) withBrokersToRemove(brokerIds []int32) *ClusterPatchRequest {
	if len(brokerIds) > 0 {
		req.Brokers = &ClusterPatchRequestBroker{Remove: brokerIds}
	}
	return req
}

func (req *ClusterPatchRequest) withPartitions(partitionCount, replicationFactor int32) *ClusterPatchRequest {
	if partitionCount > 0 {
		req.Partitions = &ClusterPatchRequestPartition{Count: &partitionCount}
	}
	if replicationFactor > 0 {
		if req.Partitions == nil {
			req.Partitions = &ClusterPatchRequestPartition{}
		}
		req.Partitions.ReplicationFactor = &replicationFactor
	}
	return req
}

type ClusterPatchRequestBroker struct {
	Count  int32   `json:"count,omitempty"`
	Add    []int32 `json:"add,omitempty"`
	Remove []int32 `json:"remove,omitempty"`
}

type ClusterPatchRequestPartition struct {
	Count             *int32 `json:"count"`
	ReplicationFactor *int32 `json:"replicationFactor"`
}

type httpStatusError struct {
	StatusCode int
	Body       []byte
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP status %d: %s", e.StatusCode, string(e.Body))
}
