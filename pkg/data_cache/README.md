# Kubeflow Data Cache

## Prerequisites

- Rust and Cargo
- AWS CLI configured with appropriate credentials
- `jq` for JSON parsing
- `nc` (netcat) for service health checks


## Development Setup

### Build the project
```bash
cargo build
```

### Build in release mode
```bash
cargo build --release
```

## Docker Build Instructions

### Build the Docker image
Run the build from the root of the repository, since the Dockerfile copies `pkg/data_cache/`
from the build context:
```bash
docker build -f cmd/data_cache/Dockerfile -t kubeflow_data_cache .
```

Both binaries take the host and port to listen on as arguments.
The host must be an IP address such as `0.0.0.0`; a hostname
like `localhost` is rejected. Both read the table to cache from the
`METADATA_LOC`, `SCHEMA_NAME` and `TABLE_NAME` environment variables,
and need AWS credentials and a region
(`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`,
`AWS_SESSION_TOKEN`, `AWS_REGION`) to read it from S3.
The head also needs `RUNTIME_ENV` or the LWS variables described in
[Environment Configuration](#environment-configuration)
to find its workers.

### Run the head service
```bash
docker run -p 50051:50051 \
  -e RUNTIME_ENV=LOCAL -e METADATA_LOC -e SCHEMA_NAME -e TABLE_NAME \
  -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_SESSION_TOKEN -e AWS_REGION \
  kubeflow_data_cache head 0.0.0.0 50051
```

### Run the worker service
```bash
docker run -p 50052:50052 \
  -e METADATA_LOC -e SCHEMA_NAME -e TABLE_NAME \
  -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_SESSION_TOKEN -e AWS_REGION \
  kubeflow_data_cache worker 0.0.0.0 50052
```

These commands start each service on its own, which is enough to check that
it starts. They do not form a working cluster: with `RUNTIME_ENV` set, the head
looks for two workers on `localhost:50052` and `localhost:50053`, which it
cannot reach from its own container. For a working local cluster, use
[`hack/data_cache/run_with_remote_table.sh`](#option-1-remote-table-testing).

## Running the System

### Option 1: Remote Table Testing

Run the system with remote table configuration using IAM roles:

```bash
../../hack/data_cache/run_with_remote_table.sh <iam-role-arn> <metadata-loc> <table-name> <schema-name> <aws-profile> [environment]
```

**Example:**
```bash
../../hack/data_cache/run_with_remote_table.sh \
  arn:aws:iam::<account_id>:role/<role_name> \
  s3a://<metadata_file_path> \
  <table_name> \
  <schema_name> \
  <account_id> \
  LOCAL
```

**Parameters:**
- `iam-role-arn` (required): IAM role ARN for AWS access
- `metadata-loc` (required): S3 location of the metadata file
- `table-name` (required): Name of the table
- `schema-name` (required): Name of the schema
- `aws-profile` (required): AWS profile name
- `environment` (optional): Runtime environment (defaults to "LOCAL")

This script will:
1. Assume the specified IAM role
2. Set up AWS credentials and environment variables
3. Start two worker nodes (ports 50052, 50053)
4. Start the head node (port 50051)
5. Wait for all services to be ready

Press `Ctrl+C` to stop all services.

## Testing

### Run Client Test
```bash
cd test
cargo run --bin client -- --endpoint http://localhost:50051 --local-rank 2 --world-size 4
```

## Environment Configuration

The system supports two runtime environments:
- **Local Development**: Set `RUNTIME_ENV=LOCAL` to use localhost workers on ports 50052/50053
- **Kubernetes/LWS**: Uses `LWS_LEADER_ADDRESS` and `LWS_GROUP_SIZE` for service discovery
