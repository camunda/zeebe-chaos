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
	"context"
	"time"

	"github.com/camunda/zeebe-chaos/go-chaos/internal"
	"github.com/spf13/cobra"
)

func AddPublishCmd(rootCmd *cobra.Command, flags *Flags) {
	publishCmd := &cobra.Command{
		Use:   "publish",
		Short: "Publish a message",
		Long:  `Publish a message to a certain partition.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			k8Client, err := createK8ClientWithFlags(flags)
			if err != nil {
				return err
			}

			port, closeFn, err := k8Client.GatewayPortForward(0, 26500)
			if err != nil {
				return err
			}
			defer closeFn()
			managementPort, closeManagementFn, err := k8Client.GatewayPortForward(0, 9600)
			if err != nil {
				return err
			}
			defer closeManagementFn()

			zbClient, err := internal.CreateZeebeClient(port, makeClientCredentials(flags))
			if err != nil {
				return err
			}
			defer zbClient.Close()

			topology, err := QueryTopology(managementPort)
			if err != nil {
				return err
			}

			// Determine partition count for message correlation
			var partitionCount int
			if topology.Routing != nil && topology.Routing.MessageCorrelation.PartitionCount > 0 {
				partitionCount = topology.Routing.MessageCorrelation.PartitionCount
			} else {
				partitionCount = int(topology.partitionCount())
			}

			correlationKey, err := internal.FindCorrelationKeyForPartition(flags.partitionId, partitionCount)
			if err != nil {
				return err
			}

			internal.LogVerbose("Send message '%s', with correaltion key '%s' (ASCII: %d) ", flags.msgName, correlationKey, int(correlationKey[0]))

			messageResponse, err := zbClient.NewPublishMessageCommand().MessageName(flags.msgName).CorrelationKey(correlationKey).TimeToLive(time.Hour * 1).Send(context.TODO())
			if err != nil {
				return err
			}
			partitionIdFromKey := internal.ExtractPartitionIdFromKey(messageResponse.Key)

			internal.LogInfo("Message was sent and returned key %d, which corresponds to partition: %d", messageResponse.Key, partitionIdFromKey)
			return nil
		},
	}

	rootCmd.AddCommand(publishCmd)
	publishCmd.Flags().IntVar(&flags.partitionId, "partitionId", 1, "Specify the id of the partition")
	publishCmd.Flags().StringVar(&flags.msgName, "msgName", "msg", "Specify the name of the message, which should be published.")
}
