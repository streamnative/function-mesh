ARG PYTHON_IMAGE=streamnative/pulsar-functions-python-runner:2.9.3.18
FROM ${PYTHON_IMAGE} AS build
USER 0
WORKDIR /src
COPY requirements.txt pyproject.toml streamnative_cloud_secrets.py ./
RUN python -m pip wheel --disable-pip-version-check --no-deps --wheel-dir /tmp/wheels . && \
    python -m pip install --disable-pip-version-check --no-cache-dir --only-binary=:all: \
    --target /provider/python -r requirements.txt /tmp/wheels/*.whl

FROM alpine:3.22
COPY --from=build /provider/python /provider/python
