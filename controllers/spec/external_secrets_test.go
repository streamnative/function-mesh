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

package spec

import (
	"strings"
	"testing"

	v1alpha1 "github.com/streamnative/function-mesh/api/compute/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

func TestMountExternalSecretProvider(t *testing.T) {
	previous := Configs
	t.Cleanup(func() { Configs = previous })
	Configs = DefaultConfigs()
	Configs.ExternalSecretProvider = ExternalSecretProviderConfig{
		Image:      "registry.example/provider@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Java:       true,
		Python:     true,
		PythonPath: "/pulsar/existing",
	}
	refs := map[string]v1alpha1.SecretRef{"credential": {Path: "db", Key: "password"}}
	statefulSet := &appsv1.StatefulSet{Spec: appsv1.StatefulSetSpec{Template: corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Env: generateBasicContainerEnv(refs, nil)}}},
	}}}
	python := &v1alpha1.PythonRuntime{}
	if err := mountExternalSecretProvider(statefulSet, nil, python, refs); err != nil {
		t.Fatal(err)
	}
	pod := statefulSet.Spec.Template.Spec
	if len(pod.InitContainers) != 1 || len(pod.Volumes) != 1 || pod.Volumes[0].EmptyDir == nil {
		t.Fatal("expected one provider-copy init container and its emptyDir")
	}
	if init := pod.InitContainers[0]; init.Image != Configs.ExternalSecretProvider.Image ||
		!strings.Contains(init.Command[2], "/provider/python/.") || strings.Contains(init.Command[2], "/provider/java") {
		t.Fatalf("unexpected Python artifact copy command: %v", init.Command)
	}
	javaSet := statefulSet.DeepCopy()
	javaSet.Spec.Template.Spec = corev1.PodSpec{Containers: []corev1.Container{{Env: generateBasicContainerEnv(refs, nil)}}}
	if err := mountExternalSecretProvider(javaSet, &v1alpha1.JavaRuntime{}, nil, refs); err != nil {
		t.Fatal(err)
	}
	if init := javaSet.Spec.Template.Spec.InitContainers[0]; init.Image != pod.InitContainers[0].Image ||
		!strings.Contains(init.Command[2], "/provider/java/.") || strings.Contains(init.Command[2], "/provider/python") {
		t.Fatalf("unexpected Java artifact copy command: %v", init.Command)
	}
	container := pod.Containers[0]
	if len(container.VolumeMounts) != 1 || !container.VolumeMounts[0].ReadOnly {
		t.Fatal("expected a read-only provider mount on the runner")
	}
	got := container.Env[len(container.Env)-1]
	if got.Name != "PYTHONPATH" || got.Value != externalSecretMount+"/python:/pulsar/existing" {
		t.Fatalf("unexpected Python import settings: %+v", got)
	}
}

func TestExternalSecretProviderRejectsAliasOverride(t *testing.T) {
	previous := Configs
	t.Cleanup(func() { Configs = previous })
	Configs = DefaultConfigs()
	Configs.ExternalSecretProvider = ExternalSecretProviderConfig{Image: "qualified", Java: true}
	refs := map[string]v1alpha1.SecretRef{"credential": {Path: "db", Key: "password"}}
	policy := v1alpha1.PodPolicy{Env: []corev1.EnvVar{{Name: "credential", Value: "override"}}}
	if err := ValidateExternalSecretOverrides(&v1alpha1.JavaRuntime{}, nil, refs, policy, nil); err == nil {
		t.Fatal("expected a conflicting alias to be rejected")
	}
}
