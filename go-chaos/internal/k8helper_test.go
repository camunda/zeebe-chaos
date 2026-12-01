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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_CreateK8ClientWithPath(t *testing.T) {
	// given
	t.Setenv("KUBECONFIG", "kubeconfigtest.yml")

	// when
	client, err := internalCreateClient("")

	// then
	assert.NoError(t, err)
	namespace, _, err := client.ClientConfig.Namespace()
	assert.NoError(t, err)
	assert.Equal(t, "kind-default", namespace)
}

func Test_ShouldReturnNamespace(t *testing.T) {
	// given
	t.Setenv("KUBECONFIG", "kubeconfigtest.yml")
	client, err := internalCreateClient("")
	require.NoError(t, err)

	// when
	currentNamespace := client.GetCurrentNamespace()

	// then
	assert.Equal(t, "kind-default", currentNamespace)

	namespace, _, err := client.ClientConfig.Namespace()
	assert.NoError(t, err)
	assert.Equal(t, namespace, currentNamespace)
}

func Test_ShouldReturnNamespaceOverride(t *testing.T) {
	// given
	t.Setenv("KUBECONFIG", "kubeconfigtest.yml")
	client, err := internalCreateClient("namespace-override")
	require.NoError(t, err)

	// when
	currentNamespace := client.GetCurrentNamespace()
	clientNamespace, _, err := client.ClientConfig.Namespace()
	assert.NoError(t, err)

	// then
	assert.Equal(t, "namespace-override", currentNamespace)
	assert.Equal(t, currentNamespace, clientNamespace)
}
