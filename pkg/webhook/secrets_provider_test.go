// Licensed to the Apache Software Foundation (ASF) under one
// or more contributor license agreements.  See the NOTICE file
// distributed with this work for additional information
// regarding copyright ownership.  The ASF licenses this file
// to you under the Apache License, Version 2.0 (the
// "License"); you may not use this file except in compliance
// with the License.  You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package webhook

import (
	"context"
	"strings"
	"testing"

	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/streamnative/function-mesh/api/compute/v1alpha1"
)

func TestFunctionUpdateValidatesNewSecretsProvider(t *testing.T) {
	ctx := admission.NewContextWithRequest(context.Background(), admission.Request{
		AdmissionRequest: admissionv1.AdmissionRequest{
			Kind: metav1.GroupVersionKind{Kind: functionKind},
		},
	})
	old := &v1alpha1.Function{}
	old.Spec.Java = &v1alpha1.JavaRuntime{Jar: "fn.jar"}
	updated := old.DeepCopy()
	updated.Spec.SecretsProvider = &v1alpha1.SecretsProvider{ClassName: "invalid;class"}
	if _, err := (&FunctionWebhook{}).ValidateUpdate(ctx, old, updated); err == nil || !strings.Contains(err.Error(), "secretsProvider.className") {
		t.Fatalf("expected an error for the new provider, got %v", err)
	}
	if _, err := (&FunctionWebhook{}).ValidateUpdate(ctx, updated, old); err != nil {
		t.Fatalf("removing an invalid provider must be allowed: %v", err)
	}
}
