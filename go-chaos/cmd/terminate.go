// Copyright 2022 Camunda Services GmbH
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
	"errors"
	"fmt"

	"github.com/camunda/zeebe-chaos/go-chaos/internal"
	"github.com/spf13/cobra"
)

func AddTerminateCommand(rootCmd *cobra.Command, flags *Flags) {
	terminateCmd := &cobra.Command{
		Use:   "terminate",
		Short: "Terminates a Zeebe node",
		Long:  `Terminates a Zeebe node, it can be chosen between: broker, gateway or a worker.`,
	}

	terminateBrokerCmd := &cobra.Command{
		Use:   "broker",
		Short: "Terminates a Zeebe broker",
		Long:  `Terminates a Zeebe broker with a certain role and given partition.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			k8Client, err := createK8ClientWithFlags(flags)
			if err != nil {
				return err
			}
			gracePeriodSec := int64(0)
			if flags.all {
				if err := restartBrokers(k8Client, "terminate", &gracePeriodSec); err != nil {
					return err
				}
			} else {
				brokerPod, err := restartBroker(k8Client, flags.nodeId, flags.partitionId, flags.role, &gracePeriodSec, makeClientCredentials(flags))
				if err != nil {
					return err
				}
				internal.LogInfo("Terminated %s", brokerPod)
			}
			return nil
		},
	}

	terminateGatewayCmd := &cobra.Command{
		Use:   "gateway",
		Short: "Terminates a Zeebe gateway",
		Long:  `Terminates a Zeebe gateway.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			k8Client, err := createK8ClientWithFlags(flags)
			if err != nil {
				return err
			}
			gracePeriodSec := int64(0)

			if flags.all {
				if err := restartGateways(k8Client, "terminate", &gracePeriodSec); err != nil {
					return err
				}
			} else {
				gatewayPod, err := restartGateway(k8Client, &gracePeriodSec)
				if err != nil {
					return err
				}
				internal.LogInfo("Restarted %s", gatewayPod)
			}
			return nil
		},
	}

	terminateWorkerCmd := &cobra.Command{
		Use:   "worker",
		Short: "Terminates a Zeebe worker",
		Long:  `Terminates a Zeebe worker.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			k8Client, err := createK8ClientWithFlags(flags)
			if err != nil {
				return err
			}
			gracePeriodSec := int64(0)
			if err := restartWorker(k8Client, flags.all, "Terminated", &gracePeriodSec); err != nil {
				return err
			}
			return nil
		},
	}

	rootCmd.AddCommand(terminateCmd)

	terminateCmd.AddCommand(terminateBrokerCmd)
	terminateBrokerCmd.Flags().StringVar(&flags.role, "role", "LEADER", "Specify the partition role [LEADER, FOLLOWER]")
	terminateBrokerCmd.Flags().IntVar(&flags.partitionId, "partitionId", 1, "Specify the id of the partition")
	terminateBrokerCmd.Flags().IntVar(&flags.nodeId, "nodeId", -1, "Specify the nodeId of the Broker")
	terminateBrokerCmd.Flags().BoolVar(&flags.all, "all", false, "Specify whether all brokers should be terminated")
	terminateBrokerCmd.MarkFlagsMutuallyExclusive("partitionId", "nodeId", "all")
	terminateBrokerCmd.MarkFlagsMutuallyExclusive("role", "all")

	terminateCmd.AddCommand(terminateGatewayCmd)
	terminateGatewayCmd.Flags().BoolVar(&flags.all, "all", false, "Specify whether all gateways should be terminated")

	terminateCmd.AddCommand(terminateWorkerCmd)
	terminateWorkerCmd.Flags().BoolVar(&flags.all, "all", false, "Specify whether all workers should be terminated")
}

// Restart a broker pod. Pod is identified either by nodeId or by partitionId and role.
// GracePeriod (in second) can be nil, which would mean using K8 default.
// Returns the broker which has been restarted
func restartBroker(k8Client internal.K8Client, nodeId int, partitionId int, role string, gracePeriod *int64, credentials *internal.ClientCredentials) (string, error) {
	port, closeFn, err := k8Client.GatewayPortForward(0, 26500)
	if err != nil {
		return "", err
	}
	defer closeFn()

	zbClient, err := internal.CreateZeebeClient(port, credentials)
	if err != nil {
		return "", err
	}
	defer zbClient.Close()

	brokerPod, err := getBrokerPod(k8Client, zbClient, nodeId, partitionId, role)
	if err != nil {
		return "", err
	}
	err = k8Client.RestartPodWithGracePeriod(brokerPod.Name, gracePeriod)
	if err != nil {
		return "", err
	}

	return brokerPod.Name, nil
}

// Restarts all brokers in the current namespace.
// GracePeriod (in second) can be nil, which would mean using K8 default.
func restartBrokers(k8Client internal.K8Client, actionName string, gracePeriod *int64) error {
	brokerPodNames, err := k8Client.GetBrokerPodNames()
	if err != nil {
		return err
	}

	if len(brokerPodNames) <= 0 {
		return errors.New(fmt.Sprintf("Expected to find a Zeebe broker in namespace %s, but none found", k8Client.GetCurrentNamespace()))
	}

	for _, brokerPodName := range brokerPodNames {
		err = k8Client.RestartPodWithGracePeriod(brokerPodName, gracePeriod)
		if err != nil {
			return err
		}
		internal.LogInfo("%s %s", actionName, brokerPodName)
	}
	return nil
}

// Restart a gateway pod. The pod is the first from a list of existing pods.
// GracePeriod (in second) can be nil, which would mean using K8 default.
// Returns the gateway which has been restarted
func restartGateway(k8Client internal.K8Client, gracePeriod *int64) (string, error) {
	gatewayPodNames, err := k8Client.GetGatewayPodNames()
	if err != nil {
		return "", err
	}

	if len(gatewayPodNames) <= 0 {
		return "", errors.New(fmt.Sprintf("Expected to find Zeebe gateway in namespace %s, but none found.", k8Client.GetCurrentNamespace()))
	}

	gatewayPod := gatewayPodNames[0]
	err = k8Client.RestartPodWithGracePeriod(gatewayPod, gracePeriod)
	if err != nil {
		return "", err
	}
	return gatewayPod, nil
}

// Restarts all gateways in the current namespace.
// GracePeriod (in second) can be nil, which would mean using K8 default.
func restartGateways(k8Client internal.K8Client, actionName string, gracePeriod *int64) error {
	gatewayPodNames, err := k8Client.GetGatewayPodNames()
	if err != nil {
		return err
	}

	if len(gatewayPodNames) <= 0 {
		return errors.New(fmt.Sprintf("Expected to find a Zeebe gateways in namespace %s, but none found", k8Client.GetCurrentNamespace()))
	}

	for _, gatewayPodName := range gatewayPodNames {
		err = k8Client.RestartPodWithGracePeriod(gatewayPodName, gracePeriod)
		if err != nil {
			return err
		}
		internal.LogInfo("%s %s", actionName, gatewayPodName)
	}
	return nil
}

// Restart a worker pod. The pod is the first from a list of existing pods, if all is not specified.
// GracePeriod (in second) can be nil, which would mean using K8 default.
// The actionName specifies whether it was restarted or terminated to log the right thing.
func restartWorker(k8Client internal.K8Client, all bool, actionName string, gracePeriod *int64) error {
	workerPods, err := k8Client.GetWorkerPods()
	if err != nil {
		return err
	}

	if workerPods == nil || len(workerPods.Items) <= 0 {
		return errors.New(fmt.Sprintf("Expected to find workers in namespace %s, but none found.", k8Client.GetCurrentNamespace()))
	}

	if all {
		for _, worker := range workerPods.Items {
			err = k8Client.RestartPodWithGracePeriod(worker.Name, gracePeriod)
			if err != nil {
				return err
			}
			internal.LogInfo("%s %s", actionName, worker.Name)
		}
	} else {
		workerPod := workerPods.Items[0]
		err = k8Client.RestartPodWithGracePeriod(workerPod.Name, gracePeriod)
		if err != nil {
			return err
		}

		internal.LogInfo("%s %s", actionName, workerPod.Name)
	}
	return nil
}
