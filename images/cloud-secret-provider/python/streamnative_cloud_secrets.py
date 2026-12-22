"""Pulsar secret provider for SNIP-199 descriptors."""

import base64
import json
import os
import re
import threading
import time


_FIELDS = {
    "aws": frozenset(("arn",)),
    "azure": frozenset(("vaultUrl", "secretName")),
    "gcp": frozenset(("secretResource",)),
}
_AWS_ARN = re.compile(
    r"arn:aws(?:-cn|-us-gov)?:secretsmanager:([a-z0-9-]+):[0-9]{12}:secret:[A-Za-z0-9/_+=.@-]+"
)
_AZURE_VAULT = re.compile(r"https://[a-z0-9][a-z0-9-]{1,22}[a-z0-9]\.vault\.azure\.net/?")
_AZURE_SECRET = re.compile("[A-Za-z0-9-]{1,127}")
_GCP_RESOURCE = re.compile(
    "projects/[a-zA-Z0-9_-]+/secrets/[a-zA-Z0-9_-]+/versions/[a-zA-Z0-9_-]+"
)


def _unique_fields(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("duplicate descriptor field")
    return result


def _descriptor(value):
    if value is None:
        return None
    marker, backend, payload = (value.split(":", 2) + ["", ""])[:3]
    if marker != "external" or backend not in _FIELDS:
        return None
    try:
        fields = json.loads(payload, object_pairs_hook=_unique_fields)
    except (ValueError, RecursionError):
        return None
    required = _FIELDS[backend]
    if not isinstance(fields, dict) or not required <= fields.keys() <= (required | {"field"}):
        return None
    if any(not isinstance(field, str) or not field for field in fields.values()):
        return None
    return backend, fields


class CloudSecretProvider:
    def __init__(self):
        self._lock = threading.Lock()
        self._values = {}
        self._clients = {}

    def init(self, config):
        pass

    def provide_secret(self, secret_name, path_to_secret):
        raw = os.environ.get(secret_name)
        parsed = _descriptor(raw)
        if parsed is None:
            return raw
        backend, fields = parsed
        with self._lock:
            cached = self._values.get(raw)
            now = time.monotonic()
            if cached is not None and now < cached[0]:
                return cached[1]
            try:
                value = self._read(backend, fields)
                if "field" in fields:
                    value = json.loads(value)[fields["field"]]
                if not isinstance(value, str):
                    raise ValueError("secret must be a string")
            except Exception:
                raise RuntimeError("External secret lookup failed for " + backend) from None
            self._values[raw] = (time.monotonic() + 30, value)
            return value

    def _read(self, backend, fields):
        if backend == "aws":
            match = _AWS_ARN.fullmatch(fields["arn"])
            if match is None:
                raise ValueError("invalid AWS secret ARN")
            region = match[1]
            client = self._clients.get(("aws", region))
            if client is None:
                import boto3
                from botocore.config import Config

                if not (os.environ.get("AWS_ROLE_ARN") and os.environ.get("AWS_WEB_IDENTITY_TOKEN_FILE")):
                    raise RuntimeError("AWS Workload Identity is required")
                session = boto3.Session()
                credentials = session.get_credentials()
                if credentials is None or credentials.method != "assume-role-with-web-identity":
                    raise RuntimeError("AWS Workload Identity is required")
                client = session.client(
                    "secretsmanager", region_name=region,
                    config=Config(connect_timeout=3, read_timeout=5, retries={"total_max_attempts": 1}),
                )
                self._clients[("aws", region)] = client
            return client.get_secret_value(SecretId=fields["arn"])["SecretString"]
        if backend == "azure":
            vault = fields["vaultUrl"]
            if not _AZURE_VAULT.fullmatch(vault) or not _AZURE_SECRET.fullmatch(fields["secretName"]):
                raise ValueError("invalid Key Vault reference")
            client = self._clients.get(("azure", vault))
            if client is None:
                from azure.identity import WorkloadIdentityCredential
                from azure.keyvault.secrets import SecretClient

                client = SecretClient(
                    vault, WorkloadIdentityCredential(connection_timeout=3, read_timeout=5, retry_total=0), retry_total=0,
                    connection_timeout=3, read_timeout=5,
                )
                self._clients[("azure", vault)] = client
            return client.get_secret(fields["secretName"]).value
        if not _GCP_RESOURCE.fullmatch(fields["secretResource"]):
            raise ValueError("invalid Google Secret Manager resource")
        client = self._clients.get(("gcp", None))
        if client is None:
            from google.auth.compute_engine import Credentials
            from google.auth.transport.requests import AuthorizedSession

            client = AuthorizedSession(Credentials(), refresh_timeout=5, max_refresh_attempts=0)
            self._clients[("gcp", None)] = client
        endpoint = "https://secretmanager.googleapis.com/v1/" + fields["secretResource"] + ":access"
        response = client.get(endpoint, timeout=(3, 5), allow_redirects=False)
        if response.status_code != 200:
            raise RuntimeError("Google Secret Manager request failed")
        return base64.b64decode(response.json()["payload"]["data"], validate=True).decode("utf-8")
