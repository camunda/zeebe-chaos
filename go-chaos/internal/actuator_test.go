// Copyright 2026 Camunda Services GmbH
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
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func Test_ShouldReadActuatorCredentialsFromSecret(t *testing.T) {
	// given
	client := CreateFakeClient()
	_, err := client.Clientset.CoreV1().Secrets(client.GetCurrentNamespace()).Create(context.TODO(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "actuator-credentials"},
		Data: map[string][]byte{
			corev1.BasicAuthUsernameKey: []byte("camunda-operator"),
			corev1.BasicAuthPasswordKey: []byte("s3cret"),
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	// when
	actuator, err := client.actuatorCredentials()

	// then
	require.NoError(t, err)
	assert.Equal(t, "camunda-operator", actuator.Username)
	assert.Equal(t, "s3cret", actuator.Password)
}

func Test_ShouldCallActuatorWithoutCredentialsWhenSecretIsMissing(t *testing.T) {
	// given
	client := CreateFakeClient()

	// when
	actuator, err := client.actuatorCredentials()

	// then
	require.NoError(t, err)
	assert.Empty(t, actuator.Username)
	assert.Empty(t, actuator.Password)
}

func Test_ShouldCallActuatorWithoutCredentialsWhenSecretIsForbidden(t *testing.T) {
	// given
	client := CreateFakeClient()
	client.Clientset.(*fake.Clientset).PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "actuator-credentials", errors.New("no access"))
	})

	// when
	actuator, err := client.actuatorCredentials()

	// then
	require.NoError(t, err)
	assert.Empty(t, actuator.Username)
	assert.Empty(t, actuator.Password)
}

func Test_ShouldFailWhenSecretReadFailsWithOtherError(t *testing.T) {
	// given
	client := CreateFakeClient()
	client.Clientset.(*fake.Clientset).PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewInternalError(errors.New("boom"))
	})

	// when
	_, err := client.actuatorCredentials()

	// then
	require.ErrorContains(t, err, "failed to read Secret actuator-credentials")
}

func Test_ShouldSendBasicAuthToActuator(t *testing.T) {
	// given
	var username, password string
	var hasAuth bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, hasAuth = r.BasicAuth()
	}))
	defer server.Close()
	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	port, err := strconv.Atoi(serverURL.Port())
	require.NoError(t, err)

	// when
	resp, err := Actuator{Port: port, Username: "camunda-operator", Password: "s3cret"}.Do("GET", "/cluster", "", nil)

	// then
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.True(t, hasAuth)
	assert.Equal(t, "camunda-operator", username)
	assert.Equal(t, "s3cret", password)
}

func Test_ShouldNotSendBasicAuthToActuatorWithoutCredentials(t *testing.T) {
	// given
	var hasAuth bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _, hasAuth = r.BasicAuth()
	}))
	defer server.Close()
	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	port, err := strconv.Atoi(serverURL.Port())
	require.NoError(t, err)

	// when
	resp, err := Actuator{Port: port}.Do("GET", "/cluster", "", nil)

	// then
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.False(t, hasAuth)
}
