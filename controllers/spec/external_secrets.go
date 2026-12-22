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
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	v1alpha1 "github.com/streamnative/function-mesh/api/compute/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

const (
	externalSecretMount          = "/opt/streamnative/cloud-secret-provider"
	externalSecretVolume         = "streamnative-cloud-secret-provider"
	javaExternalSecretProvider   = "io.streamnative.cloudsecrets.pulsar.CloudSecretProvider"
	pythonExternalSecretProvider = "streamnative_cloud_secrets.CloudSecretProvider"
)

var secretProviderDigest = regexp.MustCompile(`^[a-zA-Z0-9._:/-]+@sha256:[a-f0-9]{64}$`)

func validateExternalSecretProviderImages(images ExternalSecretProviderImages) error {
	for _, image := range []string{images.Java, images.Python} {
		if image != "" && !secretProviderDigest.MatchString(image) {
			return fmt.Errorf("external secret provider images must be pinned by sha256 digest")
		}
	}
	return nil
}

func externalSecretProviderImage(java *v1alpha1.JavaRuntime, python *v1alpha1.PythonRuntime, refs map[string]v1alpha1.SecretRef) string {
	if len(refs) == 0 {
		return ""
	}
	if java != nil {
		return Configs.ExternalSecretProviderImages.Java
	}
	if python != nil {
		return Configs.ExternalSecretProviderImages.Python
	}
	return ""
}

func mountExternalSecretProvider(sts *appsv1.StatefulSet, java *v1alpha1.JavaRuntime, python *v1alpha1.PythonRuntime, refs map[string]v1alpha1.SecretRef) error {
	image := externalSecretProviderImage(java, python, refs)
	if image == "" {
		return nil
	}
	pod := &sts.Spec.Template.Spec
	container := &pod.Containers[0]
	if err := validateExternalSecretOverrides(java, python, refs, pod.Volumes, container.VolumeMounts, container.Env); err != nil {
		return err
	}
	if slices.ContainsFunc(pod.InitContainers, func(c corev1.Container) bool { return c.Name == externalSecretVolume }) {
		return fmt.Errorf("init container name %q is reserved for the cloud secret provider", externalSecretVolume)
	}
	if java == nil && python != nil {
		pythonPath := externalSecretMount + "/python"
		if Configs.ExternalSecretProviderImages.PythonPath != "" {
			pythonPath += ":" + Configs.ExternalSecretProviderImages.PythonPath
		}
		container.Env = append(container.Env, corev1.EnvVar{Name: "PYTHONPATH", Value: pythonPath})
	}
	mount := corev1.VolumeMount{Name: externalSecretVolume, MountPath: externalSecretMount}
	pod.Volumes = append(pod.Volumes, corev1.Volume{
		Name:         externalSecretVolume,
		VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
	})
	pod.InitContainers = append(pod.InitContainers, corev1.Container{
		Name:         externalSecretVolume,
		Image:        image,
		Command:      []string{"/bin/sh", "-ec", "cp -R /provider/. " + externalSecretMount + "/"},
		VolumeMounts: []corev1.VolumeMount{mount},
	})
	mount.ReadOnly = true
	container.VolumeMounts = append(container.VolumeMounts, mount)
	return nil
}

// ValidateExternalSecretOverrides protects the operator-owned provider path and configuration.
func ValidateExternalSecretOverrides(java *v1alpha1.JavaRuntime, python *v1alpha1.PythonRuntime, refs map[string]v1alpha1.SecretRef, policy v1alpha1.PodPolicy, mounts []corev1.VolumeMount) error {
	if externalSecretProviderImage(java, python, refs) == "" {
		return nil
	}
	for _, variable := range policy.Env {
		if _, exists := refs[variable.Name]; exists {
			return fmt.Errorf("environment overrides must not shadow a declared secret alias")
		}
	}
	return validateExternalSecretOverrides(java, python, refs, policy.Volumes, mounts, policy.Env)
}

func validateExternalSecretOverrides(java *v1alpha1.JavaRuntime, python *v1alpha1.PythonRuntime, refs map[string]v1alpha1.SecretRef, volumes []corev1.Volume, mounts []corev1.VolumeMount, env []corev1.EnvVar) error {
	for _, volume := range volumes {
		if volume.Name == externalSecretVolume {
			return fmt.Errorf("volume name %q is reserved for the cloud secret provider", externalSecretVolume)
		}
	}
	for _, mount := range mounts {
		mountPath := path.Clean(mount.MountPath)
		if mount.Name == externalSecretVolume || mountPath == externalSecretMount || strings.HasPrefix(mountPath, externalSecretMount+"/") {
			return fmt.Errorf("volume mount %q is reserved for the cloud secret provider", externalSecretMount)
		}
	}
	seen := make(map[string]bool, len(refs))
	for _, variable := range env {
		if ref, exists := refs[variable.Name]; exists {
			if seen[variable.Name] || variable.ValueFrom == nil || variable.ValueFrom.SecretKeyRef == nil ||
				variable.ValueFrom.SecretKeyRef.Name != ref.Path || variable.ValueFrom.SecretKeyRef.Key != ref.Key {
				return fmt.Errorf("environment overrides must not shadow a declared secret alias")
			}
			seen[variable.Name] = true
		}
		if java == nil && python != nil && variable.Name == "PYTHONPATH" {
			return fmt.Errorf("configure the runner's PYTHONPATH through the operator for the cloud secret provider")
		}
		if java != nil && (variable.Name == "JDK_JAVA_OPTIONS" || variable.Name == "JAVA_TOOL_OPTIONS" || variable.Name == "_JAVA_OPTIONS") {
			if variable.ValueFrom != nil || strings.Contains(variable.Value, FunctionsInstanceClasspath) {
				return fmt.Errorf("Java environment options must not override the cloud secret provider classpath")
			}
		}
	}
	if java != nil && slices.ContainsFunc(java.JavaOpts, func(option string) bool { return strings.Contains(option, FunctionsInstanceClasspath) }) {
		return fmt.Errorf("javaOpts must not override the cloud secret provider classpath")
	}
	return nil
}
