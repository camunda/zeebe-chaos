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

package internal

import (
	"k8s.io/client-go/dynamic"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"

	// in order to authenticate with gcp
	// https://github.com/kubernetes/client-go/issues/242#issuecomment-314642965
	_ "k8s.io/client-go/plugin/pkg/client/auth/gcp"
)

type K8Client struct {
	ClientConfig  clientcmd.ClientConfig
	DynamicClient dynamic.Interface
	Clientset     kubernetes.Interface
	SaaSEnv       bool
}

// Returns the current namespace, defined in the kubeconfig
func (c K8Client) GetCurrentNamespace() string {
	namespace, _, _ := c.ClientConfig.Namespace()
	return namespace
}

// Creates a kubernetes client, based on the kubeconfig found by the client-go default loading rules (KUBECONFIG or ~/.kube/config)
func CreateK8Client(namespace string) (K8Client, error) {
	client, err := internalCreateClient(namespace)
	if err != nil {
		return client, err
	}

	client.SaaSEnv, err = client.isSaaSEnvironment()
	if err != nil {
		return client, err
	}

	if client.SaaSEnv {
		LogVerbose("Running experiment in SaaS environment.")
		err = prepareSaaSTargetCluster(client)
		if err != nil {
			return K8Client{}, err
		}
	} else {
		LogVerbose("Running experiment in self-managed environment.")
	}

	return client, nil
}

func prepareSaaSTargetCluster(client K8Client) error {
	LogVerbose("Pausing reconciliation preventive.")
	err := client.PauseReconciliation()
	if err != nil {
		return err
	}

	err = client.disableSaaSNamespaceSecurityLabel()
	if err != nil {
		return err
	}
	return nil
}

func internalCreateClient(namespace string) (K8Client, error) {
	clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{Context: api.Context{Namespace: namespace}})

	k8ClientConfig, err := clientConfig.ClientConfig()
	if err != nil {
		return K8Client{}, err
	}

	// create the clientset
	clientset, err := kubernetes.NewForConfig(k8ClientConfig)
	if err != nil {
		return K8Client{}, err
	}

	currentNamespace, _, _ := clientConfig.Namespace()

	LogVerbose("Connecting to %s", currentNamespace)
	dynamicClient, err := dynamic.NewForConfig(k8ClientConfig)
	if err != nil {
		return K8Client{}, err
	}

	client := K8Client{Clientset: clientset, ClientConfig: clientConfig, DynamicClient: dynamicClient}
	return client, nil
}
