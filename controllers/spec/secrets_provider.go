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
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/streamnative/function-mesh/api/compute/v1alpha1"
	corev1 "k8s.io/api/core/v1"
)

const (
	providerMount     = "/opt/function-mesh/secrets-provider"
	providerVolume    = "secrets-provider"
	providerInstaller = "install-secrets-provider"
)

var providerClass = regexp.MustCompile(`^[a-zA-Z_$][a-zA-Z0-9_$]*(\.[a-zA-Z_$][a-zA-Z0-9_$]*)*$`)

func providerArgs(provider *v1alpha1.SecretsProvider, refs map[string]v1alpha1.SecretRef, defaultClass string) []string {
	if provider == nil {
		if len(refs) == 0 {
			return nil
		}
		return []string{"--secrets_provider", defaultClass}
	}
	args := []string{"--secrets_provider", shellQuoteLiteral(provider.ClassName)}
	if len(provider.Config) > 0 {
		// The config is a string map. Escape dollars before kubelet expands $(VAR)
		// in the command, then quote the JSON for the runner's bash -c wrapper.
		data, _ := json.Marshal(provider.Config)
		literal := strings.ReplaceAll(string(data), "$", `\u0024`)
		args = append(args, "--secrets_provider_config", shellQuoteLiteral(literal))
	}
	return args
}

// ValidateSecretsProvider checks the declared runtime and pod customizations at admission.
func ValidateSecretsProvider(provider *v1alpha1.SecretsProvider,
	runtime v1alpha1.Runtime, refs map[string]v1alpha1.SecretRef, policy v1alpha1.PodPolicy, mounts []corev1.VolumeMount) error {
	if provider == nil {
		return nil
	}
	if (runtime.Java == nil) == (runtime.Python == nil) || runtime.GenericRuntime != nil || runtime.Golang != nil {
		return fmt.Errorf("secretsProvider requires a Java or Python runner")
	}
	if !providerClass.MatchString(provider.ClassName) {
		return fmt.Errorf("invalid secretsProvider.className")
	}
	for _, variable := range policy.Env {
		if _, exists := refs[variable.Name]; exists {
			return fmt.Errorf("environment overrides must not shadow a declared secret alias")
		}
	}
	init := provider.InitContainer
	if init == nil {
		return nil
	}
	if _, exists := refs["PYTHONPATH"]; runtime.Python != nil && exists {
		return fmt.Errorf("PYTHONPATH is reserved for the secrets provider")
	}
	if strings.TrimSpace(init.Image) == "" {
		return fmt.Errorf("secretsProvider.initContainer.image is required")
	}
	switch init.ImagePullPolicy {
	case "", corev1.PullAlways, corev1.PullNever, corev1.PullIfNotPresent:
	default:
		return fmt.Errorf("invalid secretsProvider.initContainer.imagePullPolicy")
	}
	dir := init.SourceDir
	if !path.IsAbs(dir) || path.Clean(dir) != dir || dir == "/" || strings.ContainsAny(dir, "$\x00\n\r") ||
		providerPathOverlaps(dir, "/opt/provider") {
		return fmt.Errorf("secretsProvider.initContainer.sourceDir must be a clean absolute directory outside /opt/provider")
	}
	if runtime.Java != nil && slices.ContainsFunc(runtime.Java.JavaOpts, func(opt string) bool {
		return strings.Contains(opt, FunctionsInstanceClasspath)
	}) {
		return fmt.Errorf("javaOpts must not override the provider instance classpath")
	}
	for _, containers := range [][]corev1.Container{policy.InitContainers, policy.Sidecars} {
		for _, c := range containers {
			if err := checkProviderContainer(c); err != nil {
				return err
			}
		}
	}
	return validateProviderPod(runtime, refs, policy.Volumes, mounts, policy.Env)
}

func providerPathOverlaps(a, b string) bool {
	return a == "/" || a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func checkProviderContainer(c corev1.Container) error {
	if c.Name == providerInstaller {
		return fmt.Errorf("container name %q is reserved", providerInstaller)
	}
	for _, m := range c.VolumeMounts {
		if m.Name == providerVolume {
			return fmt.Errorf("volume %q is reserved for the runner", providerVolume)
		}
	}
	return nil
}

func validateProviderPod(runtime v1alpha1.Runtime, refs map[string]v1alpha1.SecretRef,
	volumes []corev1.Volume, mounts []corev1.VolumeMount, env []corev1.EnvVar) error {
	for _, v := range volumes {
		if v.Name == providerVolume {
			return fmt.Errorf("volume name %q is reserved", providerVolume)
		}
	}
	for _, m := range mounts {
		if m.Name == providerVolume || providerPathOverlaps(path.Clean(m.MountPath), providerMount) {
			return fmt.Errorf("volume mount %q is reserved for the secrets provider", providerMount)
		}
	}
	seen := make(map[string]bool)
	for _, v := range env {
		if ref, ok := refs[v.Name]; ok {
			if seen[v.Name] || v.ValueFrom == nil || v.ValueFrom.SecretKeyRef == nil ||
				v.ValueFrom.SecretKeyRef.Name != ref.Path || v.ValueFrom.SecretKeyRef.Key != ref.Key {
				return fmt.Errorf("environment overrides must not shadow a declared secret alias")
			}
		}
		if runtime.Python != nil && v.Name == "PYTHONPATH" && (seen[v.Name] || v.ValueFrom != nil) {
			return fmt.Errorf("secretsProvider requires at most one literal PYTHONPATH")
		}
		if runtime.Java != nil && (v.Name == "JDK_JAVA_OPTIONS" || v.Name == "JAVA_TOOL_OPTIONS" || v.Name == "_JAVA_OPTIONS") &&
			(v.ValueFrom != nil || strings.Contains(v.Value, FunctionsInstanceClasspath)) {
			return fmt.Errorf("environment options must not override the Java provider instance classpath")
		}
		seen[v.Name] = true
	}
	return nil
}

// installSecretsProvider runs after backend overrides, so validation also covers the final pod.
func installSecretsProvider(pod *corev1.PodSpec, runnerName string, provider *v1alpha1.SecretsProvider,
	runtime v1alpha1.Runtime, refs map[string]v1alpha1.SecretRef, policy v1alpha1.PodPolicy, mounts []corev1.VolumeMount) error {
	if err := ValidateSecretsProvider(provider, runtime, refs, policy, mounts); err != nil {
		return err
	}
	if provider == nil || provider.InitContainer == nil {
		return nil
	}
	var runner *corev1.Container
	for i := range pod.Containers {
		c := &pod.Containers[i]
		if c.Name == runnerName {
			if runner != nil {
				return fmt.Errorf("duplicate runner container %q", runnerName)
			}
			runner = c
		} else if err := checkProviderContainer(*c); err != nil {
			return err
		}
	}
	if runner == nil {
		return fmt.Errorf("runner container %q missing", runnerName)
	}
	for _, c := range pod.InitContainers {
		if err := checkProviderContainer(c); err != nil {
			return err
		}
	}
	if err := validateProviderPod(runtime, refs, pod.Volumes, runner.VolumeMounts, runner.Env); err != nil {
		return err
	}
	init := provider.InitContainer
	installer := corev1.Container{
		Name:            providerInstaller,
		Image:           init.Image,
		ImagePullPolicy: init.ImagePullPolicy,
		Command:         []string{"/bin/sh", "-ec"},
		Args:            []string{`cp -R "$1"/. /opt/provider/`, providerInstaller, init.SourceDir},
		VolumeMounts:    []corev1.VolumeMount{{Name: providerVolume, MountPath: "/opt/provider"}},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: new(bool),
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
	}
	if installer.ImagePullPolicy == "" {
		installer.ImagePullPolicy = corev1.PullIfNotPresent
	}
	if init.Resources != nil {
		installer.Resources = *init.Resources.DeepCopy()
	}
	pod.Volumes = append(pod.Volumes, corev1.Volume{Name: providerVolume, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
	pod.InitContainers = append(pod.InitContainers, installer)
	runner.VolumeMounts = append(runner.VolumeMounts, corev1.VolumeMount{Name: providerVolume, MountPath: providerMount, ReadOnly: true})
	if runtime.Python != nil {
		for i, v := range runner.Env {
			if v.Name == "PYTHONPATH" {
				runner.Env[i].Value = providerMount
				if v.Value != "" {
					runner.Env[i].Value += ":" + v.Value
				}
				return nil
			}
		}
		runner.Env = append(runner.Env, corev1.EnvVar{Name: "PYTHONPATH", Value: providerMount})
	}
	return nil
}
