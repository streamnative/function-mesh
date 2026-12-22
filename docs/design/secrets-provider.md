# Custom Pulsar secrets providers

A Java Function, Source or Sink, or a Python Function, can select a custom
Pulsar secrets provider. Install the updated CRDs and controller before setting
`spec.secretsProvider`. Omit the field to keep the existing environment provider
when `secretsMap` is populated. The same fields apply to workloads embedded in a FunctionMesh.

## Provider delivered in an image

```yaml
spec:
  secretsMap:
    DB_PASSWORD:
      path: db
      key: password
  secretsProvider:
    className: example.secrets.Provider
    config:
      region: us-east-1
    initContainer:
      image: registry.example.com/secrets-provider:1
      imagePullPolicy: IfNotPresent
      sourceDir: /provider/java
      resources:
        requests:
          memory: 64Mi
```

The runner receives `className` as `--secrets_provider`. An optional string map
is passed as JSON in `--secrets_provider_config`. Use non-sensitive options only.
The CR and command line expose these values. Existing aliases still use
`secretKeyRef` in the runner environment.

Provide a trusted image with `/bin/sh`, `cp`, and a readable absolute source directory.
The controller appends an `install-secrets-provider` init container that copies the
directory contents to a dedicated `secrets-provider` emptyDir. The installer mounts
the volume at `/opt/provider`, so the source must be separate from that directory.
The runner mounts it read-only at `/opt/function-mesh/secrets-provider`. The directory
survives runner restarts in the same Pod. The installer only copies code and dependencies.
Image pull secrets and the service account come from the existing Pod policy.
The pull policy defaults to `IfNotPresent`. Resources are optional.

- **Java** packages the provider JAR and dependencies directly under the source
  directory. The controller appends the mounted JARs to
  `pulsar.functions.instance.classpath`, preserving `/pulsar/lib/*`. Avoid
  overriding that property or bundling a second copy of the runner's provider SPI.
- **Python** uses a dotted class name and a source directory containing installed
  packages and dependencies compatible with the runner. The controller prepends the
  mount to a single literal `PYTHONPATH` in `spec.pod.env`. Include any required
  image-defined paths there. A duplicate or valueFrom-based path is rejected.

## Provider already installed in the runner

```yaml
spec:
  secretsProvider:
    className: example.secrets.Provider
```

Omit `initContainer` when the provider is already available to the Java instance
classloader or Python import system. The controller leaves the runner paths and
volumes untouched. Go and generic runtimes do not support this extension.

Treat the provider as executable workload code. Restrict who can set these fields
and which images can run in the namespace. A failed install blocks runner startup.
Changing the provider image in the workload spec rolls the StatefulSet Pods.
