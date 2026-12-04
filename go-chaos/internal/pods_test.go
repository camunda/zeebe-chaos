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
	"context"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func Test_GetSelfManagedBrokerPods(t *testing.T) {
	// given
	selector, err := metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)

	k8Client := CreateFakeClient()
	k8Client.CreatePodWithLabels(t, selector)

	// when
	pods, err := k8Client.GetBrokerPods()

	// then
	require.NoError(t, err)
	require.NotNil(t, pods)
	require.NotEmpty(t, pods.Items)
	assert.Equal(t, "testPod", pods.Items[0].Name, "Expected to retrieve pod")
}

func Test_GetSelfManagedBrokerPodNames(t *testing.T) {
	// given
	selector, err := metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)

	k8Client := CreateFakeClient()
	k8Client.CreatePodWithLabels(t, selector)

	// when
	names, err := k8Client.GetBrokerPodNames()

	// then
	require.NoError(t, err)
	require.NotNil(t, names)
	require.NotEmpty(t, names)
	assert.Equal(t, "testPod", names[0], "Expected to retrieve pod")
}

func Test_GetSaasBrokerPods(t *testing.T) {
	// given
	selector, err := metav1.ParseToLabelSelector(getSaasBrokerLabels())
	require.NoError(t, err)

	k8Client := CreateFakeClient()
	k8Client.createSaaSCRD(t)
	k8Client.CreatePodWithLabels(t, selector)

	// when
	pods, err := k8Client.GetBrokerPods()

	// then
	require.NoError(t, err)
	require.NotNil(t, pods)
	require.NotEmpty(t, pods.Items)
	assert.Equal(t, "testPod", pods.Items[0].Name, "Expected to retrieve pod")
}

func Test_GetBrokersInOrder(t *testing.T) {
	// given
	selector, err := metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)

	k8Client := CreateFakeClient()
	k8Client.CreatePodWithLabelsAndName(t, selector, "zeebe-0")
	k8Client.CreatePodWithLabelsAndName(t, selector, "zeebe-1")

	// when
	pods, err := k8Client.GetBrokerPods()

	// then
	require.NoError(t, err)
	require.NotNil(t, pods)
	require.NotEmpty(t, pods.Items)
	assert.Equal(t, "zeebe-0", pods.Items[0].Name, "Expected to retrieve pod")
	assert.Equal(t, "zeebe-1", pods.Items[1].Name, "Expected to retrieve pod")
}

func Test_GetNoBrokerPods(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// when
	pods, err := k8Client.GetBrokerPods()

	// then
	require.NoError(t, err)
	require.NotNil(t, pods)
	require.Empty(t, pods.Items)
}

func Test_GetNoBrokerPodNames(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// when
	names, err := k8Client.GetBrokerPodNames()

	// then
	require.NoError(t, err)
	require.NotNil(t, names)
	require.Empty(t, names)
}

func Test_GetSelfManagedGatewayPod(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// gateway
	selector, err := metav1.ParseToLabelSelector(getSelfManagedGatewayLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "gateway")

	// broker
	selector, err = metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "broker")

	// when
	pods, err := k8Client.GetGatewayPods()

	// then
	require.NoError(t, err)
	require.NotNil(t, pods)
	require.NotEmpty(t, pods)
	assert.Equal(t, "gateway", pods.Items[0].Name, "Expected to retrieve gateway")
}

func Test_GetSelfManagedGatewayPodNames(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// gateway
	selector, err := metav1.ParseToLabelSelector(getSelfManagedGatewayLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "gateway")

	// broker
	selector, err = metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "broker")

	// when
	names, err := k8Client.GetGatewayPodNames()

	// then
	require.NoError(t, err)
	require.NotNil(t, names)
	require.NotEmpty(t, names)
	assert.Equal(t, "gateway", names[0], "Expected to retrieve gateway")
}

func Test_GetSaasGatewayPodNamesPre8dot9(t *testing.T) {
	// given
	k8Client := CreateFakeClient()
	k8Client.createSaaSCRD(t)

	// gateway
	selector, err := metav1.ParseToLabelSelector("app.kubernetes.io/app=zeebe-gateway,app.kubernetes.io/component=standalone-gateway")
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "gateway")

	// broker
	selector, err = metav1.ParseToLabelSelector(getSaasBrokerLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "broker")

	// when
	names, err := k8Client.GetGatewayPodNames()

	// then
	require.NoError(t, err)
	require.NotNil(t, names)
	require.NotEmpty(t, names)
	assert.Equal(t, "gateway", names[0], "Expected to retrieve gateway")
}

func Test_GetSaasGatewayPodNames(t *testing.T) {
	// given
	k8Client := CreateFakeClient()
	k8Client.createSaaSCRD(t)

	// gateway
	selector, err := metav1.ParseToLabelSelector("app.kubernetes.io/app=camunda,app.kubernetes.io/component=camunda-gateway")
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "gateway")

	// broker
	selector, err = metav1.ParseToLabelSelector(getSaasBrokerLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "broker")

	// when
	names, err := k8Client.GetGatewayPodNames()

	// then
	require.NoError(t, err)
	require.NotNil(t, names)
	require.NotEmpty(t, names)
	assert.Equal(t, "gateway", names[0], "Expected to retrieve gateway")
}

func Test_GetSaaSGatewayPodPre8dot9(t *testing.T) {
	// given
	k8Client := CreateFakeClient()
	k8Client.createSaaSCRD(t)

	// gateway
	selector, err := metav1.ParseToLabelSelector("app.kubernetes.io/app=zeebe-gateway,app.kubernetes.io/component=standalone-gateway")
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "gateway")

	// broker
	selector, err = metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "broker")

	// when
	pods, err := k8Client.GetGatewayPods()

	// then
	require.NoError(t, err)
	require.NotNil(t, pods)
	require.NotEmpty(t, pods)
	assert.Equal(t, "gateway", pods.Items[0].Name, "Expected to retrieve gateway")
}

func Test_GetSaaSGatewayPod(t *testing.T) {
	// given
	k8Client := CreateFakeClient()
	k8Client.createSaaSCRD(t)

	// gateway
	selector, err := metav1.ParseToLabelSelector("app.kubernetes.io/app=camunda,app.kubernetes.io/component=camunda-gateway")
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "gateway")

	// broker
	selector, err = metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "broker")

	// when
	pods, err := k8Client.GetGatewayPods()

	// then
	require.NoError(t, err)
	require.NotNil(t, pods)
	require.NotEmpty(t, pods)
	assert.Equal(t, "gateway", pods.Items[0].Name, "Expected to retrieve gateway")
}

func Test_GetNoGatewayPods(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// when
	pods, err := k8Client.GetGatewayPods()

	// then
	require.NoError(t, err)
	require.NotNil(t, pods)
	require.Empty(t, pods.Items)
}

func Test_GetNoGatewayPodNames(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// when
	names, err := k8Client.GetGatewayPodNames()

	// then
	require.NoError(t, err)
	require.NotNil(t, names)
	require.Empty(t, names)
}

func Test_GetEmbeddedGateway(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// broker
	selector, err := metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, selector, "broker")

	// when
	names, err := k8Client.GetGatewayPodNames()

	// then
	require.NoError(t, err)
	require.NotNil(t, names)
	require.NotEmpty(t, names)
	assert.Equal(t, "broker", names[0], "Expected to retrieve broker")
}

func Test_ShouldReturnTrueWhenBrokersAreReady(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// broker
	selector, err := metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)
	k8Client.CreateBrokerPodsWithStatus(t, selector, "broker1", v1.PodRunning, true)
	k8Client.CreateBrokerPodsWithStatus(t, selector, "broker2", v1.PodRunning, true)

	gatewaySelector, err := metav1.ParseToLabelSelector(getSelfManagedGatewayLabels())
	require.NoError(t, err)
	k8Client.CreateDeploymentWithLabelsAndName(t, gatewaySelector, "gateway")

	// when
	err = k8Client.AwaitReadinessWithTimeout(100*time.Millisecond, 1*time.Millisecond)

	// then
	require.NoError(t, err)
}

func Test_ShouldReturnErrorWhenAtleastOneBrokerIsNotReady(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// broker
	selector, err := metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)
	k8Client.CreateBrokerPodsWithStatus(t, selector, "broker1", v1.PodRunning, true)
	k8Client.CreateBrokerPodsWithStatus(t, selector, "broker2", v1.PodRunning, false)

	gatewaySelector, err := metav1.ParseToLabelSelector(getSelfManagedGatewayLabels())
	require.NoError(t, err)
	k8Client.CreateDeploymentWithLabelsAndName(t, gatewaySelector, "gateway")

	// when
	err = k8Client.AwaitReadinessWithTimeout(100*time.Millisecond, 1*time.Second)

	// then
	require.Error(t, err)
}

func Test_ShouldReturnErrorWhenAtleastOneBrokerIsNotRunning(t *testing.T) {
	// given
	k8Client := CreateFakeClient()

	// broker
	selector, err := metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)
	k8Client.CreateBrokerPodsWithStatus(t, selector, "broker1", v1.PodRunning, true)
	k8Client.CreateBrokerPodsWithStatus(t, selector, "broker2", v1.PodPending, true)

	gatewaySelector, err := metav1.ParseToLabelSelector(getSelfManagedGatewayLabels())
	require.NoError(t, err)
	k8Client.CreateDeploymentWithLabelsAndName(t, gatewaySelector, "gateway")

	// when
	err = k8Client.AwaitReadinessWithTimeout(100*time.Millisecond, 1*time.Second)

	// then
	require.Error(t, err)
}

func Test_GatewayPortForward_ServiceSelection(self *testing.T) {
	t := self // alias to follow existing style if needed
	k8Client := CreateFakeClient()

	// create gateway pod with labels
	gatewaySelector, err := metav1.ParseToLabelSelector(getSelfManagedGatewayLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, gatewaySelector, "gateway-0")

	// create broker pod just to ensure it isn't chosen erroneously
	brokerSelector, err := metav1.ParseToLabelSelector(getSelfManagedBrokerLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, brokerSelector, "broker-0")

	// create a service selecting the gateway labels with explicit port mapping
	servicePorts := []v1.ServicePort{{Port: 26500}}
	k8Client.CreateServiceWithSelector(t, "test-gateway-service", gatewaySelector.MatchLabels, servicePorts)

	// exercise resolution (no actual port forward due to fake client config)
	podName, svcName, selector, targetPort, err := k8Client.resolveGatewayServiceTarget(26500)
	require.NoError(t, err)

	assert.Equal(t, "gateway-0", podName, "expected gateway pod to be selected")
	assert.Equal(t, "test-gateway-service", svcName)
	assert.Contains(t, selector, "app.kubernetes.io/component=zeebe-gateway")
	assert.Equal(t, 26500, targetPort)
}

func Test_GatewayPortForward_ServiceSelection_NoServiceReturnsError(t *testing.T) {
	k8Client := CreateFakeClient()
	// create a gateway pod but deliberately no service so selection should fail
	gatewaySelector, err := metav1.ParseToLabelSelector(getSelfManagedGatewayLabels())
	require.NoError(t, err)
	k8Client.CreatePodWithLabelsAndName(t, gatewaySelector, "gateway-0")

	_, _, _, _, err = k8Client.resolveGatewayServiceTarget(26500)

	require.Error(t, err, "expected error when no gateway service exists")
}

func Test_StartDebugContainerWithoutTargetContainer(t *testing.T) {
	// given
	k8Client := CreateFakeClient()
	k8Client.CreatePodWithContainers(t, "camunda-0", "orchestration")

	// when
	name, err := k8Client.startDebugContainer("camunda-0", "", defaultNetworkDebugImage, []string{"true"})

	// then
	require.NoError(t, err)
	pod, err := k8Client.Clientset.CoreV1().Pods(k8Client.GetCurrentNamespace()).Get(context.TODO(), "camunda-0", metav1.GetOptions{})
	require.NoError(t, err)
	require.Len(t, pod.Spec.EphemeralContainers, 1)
	assert.Equal(t, name, pod.Spec.EphemeralContainers[0].Name)
	assert.Empty(t, pod.Spec.EphemeralContainers[0].TargetContainerName)
}

func Test_StartDebugContainerTargetsNamedContainer(t *testing.T) {
	// given
	k8Client := CreateFakeClient()
	k8Client.CreatePodWithContainers(t, "camunda-0", "sidecar", "zeebe")

	// when
	_, err := k8Client.startDebugContainer("camunda-0", "zeebe", defaultNetworkDebugImage, []string{"true"})

	// then
	require.NoError(t, err)
	pod, err := k8Client.Clientset.CoreV1().Pods(k8Client.GetCurrentNamespace()).Get(context.TODO(), "camunda-0", metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "zeebe", pod.Spec.EphemeralContainers[0].TargetContainerName)
}

func Test_AwaitDebugContainerSucceedsOnZeroExitCode(t *testing.T) {
	// given
	k8Client := CreateFakeClient()
	k8Client.CreatePodWithDebugContainerExit(t, "camunda-0", "debug-abc", 0)

	// when
	err := k8Client.awaitDebugContainer("camunda-0", "debug-abc", time.Second, time.Millisecond)

	// then
	require.NoError(t, err)
}

func Test_AwaitDebugContainerFailsOnNonZeroExitCode(t *testing.T) {
	// given
	k8Client := CreateFakeClient()
	k8Client.CreatePodWithDebugContainerExit(t, "camunda-0", "debug-abc", 127)

	// when
	err := k8Client.awaitDebugContainer("camunda-0", "debug-abc", time.Second, time.Millisecond)

	// then
	require.ErrorContains(t, err, "exited with code 127")
}

func Test_AwaitDebugContainerTimesOutWhileRunning(t *testing.T) {
	// given
	k8Client := CreateFakeClient()
	k8Client.CreatePodWithContainers(t, "camunda-0", "zeebe")

	// when
	err := k8Client.awaitDebugContainer("camunda-0", "debug-abc", 50*time.Millisecond, time.Millisecond)

	// then
	require.ErrorContains(t, err, "did not finish")
}
