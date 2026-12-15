#!/usr/bin/env bash
#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements.  See the NOTICE file
# distributed with this work for additional information
# regarding copyright ownership.  The ASF licenses this file
# to you under the Apache License, Version 2.0 (the
# "License"); you may not use this file except in compliance
# with the License.  You may obtain a copy of the License at
#
#   http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.
#

set -euo pipefail

check_crds() {
    local enabled="$1" provider="$2"
    shift 2
    echo "Checking CRDs with admissionWebhook.enabled=$enabled and provider=$provider"
    helm template mesh charts/function-mesh-operator --namespace mesh-test --is-upgrade \
        --set "admissionWebhook.enabled=$enabled" "$@" |
        yq -o=json -I=0 'select(.kind == "CustomResourceDefinition")' |
        jq -es --argjson enabled "$enabled" --arg provider "$provider" '
            (map(.metadata.name) | sort) ==
                (["backendconfigs", "functionmeshes", "functions", "sinks", "sources"]
                 | map(. + ".compute.functionmesh.io"))
            and all(.[];
                .metadata.annotations["cert-manager.io/inject-ca-from"] as $ca |
                if $enabled and .spec.names.kind != "FunctionMesh" then
                    .spec.conversion.strategy == "Webhook" and
                    .spec.conversion.webhook.clientConfig.service.namespace == "mesh-test" and
                    (if $provider == "cert-manager" then
                        $ca == "mesh-test/function-mesh-admission-webhook-server-cert"
                    else $ca == null end)
                else
                    .spec.conversion == null and $ca == null
                end)
        '
}

check_crds true cert-manager
check_crds true custom --set admission-webhook.admissionWebhook.certificate.provider=custom
check_crds false none
# A saved subchart override must not re-enable conversion when the parent disables webhooks.
check_crds false none --set admission-webhook.admissionWebhook.enabled=true
