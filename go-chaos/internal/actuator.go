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
	"bytes"
	"context"
	"fmt"
	"net/http"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	actuatorPort       = 9600
	actuatorSecretName = "actuator-credentials"
)

// Actuator is a port-forwarded management endpoint of the gateway. Clusters that run behind the operator's
// actuator proxy require basic auth; Username is empty for clusters without it.
type Actuator struct {
	Port     int
	Username string
	Password string
}

// Do sends a request to path of the management endpoint, relative to "/actuator" (for example "/cluster").
func (a Actuator) Do(method, path, contentType string, body []byte) (*http.Response, error) {
	request, err := http.NewRequest(method, fmt.Sprintf("http://localhost:%d/actuator%s", a.Port, path), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if a.Username != "" {
		request.SetBasicAuth(a.Username, a.Password)
	}
	return http.DefaultClient.Do(request)
}

// MustActuatorPortForward port-forwards the management port of the gateway and reads the credentials of the
// actuator proxy from the Secret actuator-credentials of the current namespace, if it exists.
func (c K8Client) MustActuatorPortForward() (Actuator, func()) {
	actuator, err := c.actuatorCredentials()
	if err != nil {
		panic(err)
	}

	if actuator.Username != "" {
		LogVerbose("Actuator calls will be authenticated with the credentials of Secret %s", actuatorSecretName)
	} else {
		LogVerbose("Actuator calls will not be authenticated")
	}

	port, closeFn := c.MustGatewayPortForward(0, actuatorPort)
	actuator.Port = port
	return actuator, closeFn
}

func (c K8Client) actuatorCredentials() (Actuator, error) {
	secret, err := c.Clientset.CoreV1().Secrets(c.GetCurrentNamespace()).Get(context.TODO(), actuatorSecretName, metav1.GetOptions{})
	switch {
	case err == nil:
		return Actuator{
			Username: string(secret.Data[corev1.BasicAuthUsernameKey]),
			Password: string(secret.Data[corev1.BasicAuthPasswordKey]),
		}, nil
	case apierrors.IsNotFound(err):
		LogVerbose("Secret %s not found, calling the actuator without authentication: %s", actuatorSecretName, err)
		return Actuator{}, nil
	case apierrors.IsForbidden(err):
		LogInfo("Secret %s not readable, calling the actuator without authentication: %s", actuatorSecretName, err)
		return Actuator{}, nil
	default:
		return Actuator{}, fmt.Errorf("failed to read Secret %s: %w", actuatorSecretName, err)
	}
}
