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
	"context"
	"encoding/json"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/streamnative/function-mesh/api/compute/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func sampleProvider(dir string) *v1alpha1.SecretsProvider {
	return &v1alpha1.SecretsProvider{
		ClassName: "example.CustomProvider",
		InitContainer: &v1alpha1.SecretsProviderInitContainer{
			Image: "example/provider:1", SourceDir: dir,
			Resources: &corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("32Mi")}},
		},
	}
}

func TestJavaSecretsProvider(t *testing.T) {
	refs := map[string]v1alpha1.SecretRef{"DB_PASSWORD": {Path: "db", Key: "password"}}
	f, source, sink := makeFunctionSample("fn"), makeSourceSample("source"), makeSinkSample("sink")
	p := sampleProvider("/java")
	f.Spec.SecretsProvider, source.Spec.SecretsProvider, sink.Spec.SecretsProvider = p, p, p
	f.Spec.SecretsMap, source.Spec.SecretsMap, sink.Spec.SecretsMap = refs, refs, refs
	f.Spec.Pod.Sidecars = []corev1.Container{{Name: "sidecar"}}
	f.Spec.Pod.InitContainers = []corev1.Container{{Name: "existing"}}
	fs, err := MakeFunctionStatefulSet(context.Background(), nil, f)
	if err != nil {
		t.Fatal(err)
	}
	ss, err := MakeSourceStatefulSet(context.Background(), nil, source)
	if err != nil {
		t.Fatal(err)
	}
	ks, err := MakeSinkStatefulSet(context.Background(), nil, sink)
	if err != nil {
		t.Fatal(err)
	}
	if fs.Spec.Template.Spec.InitContainers[0].Name != "existing" || len(fs.Spec.Template.Spec.Containers[0].VolumeMounts) != 0 {
		t.Fatal("provider must preserve existing init containers and leave sidecars alone")
	}
	for name, pod := range map[string]corev1.PodSpec{FunctionContainerName: fs.Spec.Template.Spec, SourceContainerName: ss.Spec.Template.Spec, SinkContainerName: ks.Spec.Template.Spec} {
		init := pod.InitContainers[len(pod.InitContainers)-1]
		v := pod.Volumes[len(pod.Volumes)-1]
		if init.Name != providerInstaller || init.Args[2] != "/java" || init.Image != "example/provider:1" || init.ImagePullPolicy != corev1.PullIfNotPresent ||
			init.Resources.Requests.Memory().String() != "32Mi" || v.EmptyDir == nil || v.Name != providerVolume || init.VolumeMounts[0].ReadOnly || init.VolumeMounts[0].Name != v.Name {
			t.Fatalf("invalid provider delivery for %s", name)
		}
		found := false
		for _, c := range pod.Containers {
			if c.Name != name {
				continue
			}
			found = true
			m := c.VolumeMounts[len(c.VolumeMounts)-1]
			cmd := strings.Join(c.Command, " ")
			if !m.ReadOnly || m.MountPath != providerMount || m.Name != v.Name ||
				!strings.Contains(cmd, "-Dpulsar.functions.instance.classpath=/pulsar/lib/*:"+providerMount+"/*") ||
				strings.Count(cmd, providerMount) != 1 || !strings.Contains(cmd, "--secrets_provider 'example.CustomProvider'") ||
				strings.Contains(cmd, "EnvironmentBasedSecretsProvider") {
				t.Fatalf("unexpected %s runner command or mount: %v %v", name, cmd, m)
			}
			alias := false
			for _, ev := range c.Env {
				if ev.Name == "DB_PASSWORD" && ev.ValueFrom.SecretKeyRef.Key == "password" {
					alias = true
				}
			}
			if !alias {
				t.Fatal("lost secretKeyRef")
			}
		}
		if !found {
			t.Fatal("missing runner")
		}
	}
}

func TestPythonSecretsProvider(t *testing.T) {
	f := makeFunctionSample("py")
	f.Spec.Java = nil
	f.Spec.Python = &v1alpha1.PythonRuntime{Py: "test.py"}
	f.Spec.SecretsProvider = sampleProvider("/python")
	f.Spec.SecretsProvider.InitContainer.ImagePullPolicy = corev1.PullAlways
	f.Spec.Pod.Env = []corev1.EnvVar{{Name: "PYTHONPATH", Value: "/runner"}}
	fs, err := MakeFunctionStatefulSet(context.Background(), nil, f)
	if err != nil {
		t.Fatal(err)
	}
	pod := fs.Spec.Template.Spec
	init := pod.InitContainers[len(pod.InitContainers)-1]
	if init.Args[2] != "/python" || init.ImagePullPolicy != corev1.PullAlways {
		t.Fatal("wrong Python payload")
	}
	c := pod.Containers[0]
	if !strings.Contains(strings.Join(c.Command, " "), "--secrets_provider 'example.CustomProvider'") {
		t.Fatal(c.Command)
	}
	count := 0
	for _, ev := range c.Env {
		if ev.Name == "PYTHONPATH" {
			count++
			if ev.Value != providerMount+":/runner" {
				t.Fatal(ev)
			}
		}
	}
	if count != 1 || f.Spec.Pod.Env[0].Value != "/runner" {
		t.Fatal("unexpected PYTHONPATH merge")
	}
}

func TestSecretsProviderArgs(t *testing.T) {
	f := makeFunctionSample("fn")
	if strings.Contains(strings.Join(makeFunctionContainer(f).Command, " "), "--secrets_provider") {
		t.Fatal("unexpected provider")
	}
	f.Spec.SecretsMap = map[string]v1alpha1.SecretRef{"x": {Key: "key", Path: "name"}}
	if !strings.Contains(strings.Join(makeFunctionContainer(f).Command, " "), "--secrets_provider org.apache.pulsar.functions.secretsprovider.EnvironmentBasedSecretsProvider") {
		t.Fatal("missing legacy provider")
	}
	f.Spec.SecretsProvider = &v1alpha1.SecretsProvider{ClassName: "example.Provider", Config: map[string]string{"option": "a'b $(NAME) \"x\""}}
	fs, err := MakeFunctionStatefulSet(context.Background(), nil, f)
	if err != nil {
		t.Fatal(err)
	}
	cmd := strings.Join(fs.Spec.Template.Spec.Containers[0].Command, " ")
	if strings.Contains(cmd, providerMount) || strings.Contains(cmd, "$(NAME)") || !strings.Contains(cmd, "--secrets_provider_config ") {
		t.Fatal(cmd)
	}
	args := providerArgs(f.Spec.SecretsProvider, nil, "")
	data, err := exec.Command("bash", "-c", "printf %s "+args[3]).Output()
	var cfg map[string]string
	if err != nil || json.Unmarshal(data, &cfg) != nil || !reflect.DeepEqual(cfg, f.Spec.SecretsProvider.Config) {
		t.Fatalf("config did not round trip: %s %v", data, err)
	}
}

func TestSecretsProviderValidation(t *testing.T) {
	for name, mutate := range map[string]func(*v1alpha1.FunctionSpec){
		"runtime": func(s *v1alpha1.FunctionSpec) {
			s.Runtime = v1alpha1.Runtime{GenericRuntime: &v1alpha1.GenericRuntime{Language: "python"}}
		},
		"class": func(s *v1alpha1.FunctionSpec) { s.SecretsProvider.ClassName = "bad;cmd" },
		"path":  func(s *v1alpha1.FunctionSpec) { s.SecretsProvider.InitContainer.SourceDir = "/foo/../bar" },
		"alias": func(s *v1alpha1.FunctionSpec) { s.Pod.Env = []corev1.EnvVar{{Name: "ALIAS", Value: "override"}} },
		"classpath": func(s *v1alpha1.FunctionSpec) {
			s.Java.JavaOpts = []string{"-D" + FunctionsInstanceClasspath + "=/other"}
		},
		"volume": func(s *v1alpha1.FunctionSpec) { s.Pod.Volumes = []corev1.Volume{{Name: providerVolume}} },
		"mount": func(s *v1alpha1.FunctionSpec) {
			s.VolumeMounts = []corev1.VolumeMount{{MountPath: "/opt/function-mesh"}}
		},
		"installer": func(s *v1alpha1.FunctionSpec) { s.Pod.InitContainers = []corev1.Container{{Name: providerInstaller}} },
		"sidecar": func(s *v1alpha1.FunctionSpec) {
			s.Pod.Sidecars = []corev1.Container{{VolumeMounts: []corev1.VolumeMount{{Name: providerVolume}}}}
		},
		"pathRef": func(s *v1alpha1.FunctionSpec) {
			s.Java = nil
			s.Python = &v1alpha1.PythonRuntime{Py: "test.py"}
			s.Pod.Env = []corev1.EnvVar{{Name: "PYTHONPATH", ValueFrom: &corev1.EnvVarSource{}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := makeFunctionSample("fn")
			f.Spec.SecretsProvider = sampleProvider("/java")
			f.Spec.SecretsMap = map[string]v1alpha1.SecretRef{"ALIAS": {Key: "key", Path: "name"}}
			mutate(&f.Spec)
			s := f.Spec
			if ValidateSecretsProvider(s.SecretsProvider, s.Runtime, s.SecretsMap, s.Pod, s.VolumeMounts) == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
