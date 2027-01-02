// Copyright The Kubeflow Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

use crate::config::config::CacheConfig;
use arrow::array::UInt64Array;
use arrow::record_batch::RecordBatch;
use arrow_flight::FlightClient;
use arrow_flight::encode::FlightDataEncoderBuilder;
use arrow_schema::{DataType, SchemaRef};
use datafusion::common::exec_err;
use datafusion::error::{DataFusionError, Result};
use datafusion::execution::{SendableRecordBatchStream, TaskContext};
use datafusion::physical_expr::{EquivalenceProperties, Partitioning};
use datafusion::physical_plan::execution_plan::{Boundedness, EmissionType};
use datafusion::physical_plan::stream::RecordBatchStreamAdapter;
use datafusion::physical_plan::{
    DisplayAs, DisplayFormatType, EmptyRecordBatchStream, ExecutionPlan, PlanProperties,
};
use futures::{StreamExt, TryStreamExt};
use std::any::Any;
use std::collections::HashMap;
use std::fmt::{Debug, Formatter};
use std::sync::Arc;
use std::time::Duration;
use tokio::time::{Instant, sleep};
use tracing::{error, info, warn};

/// Maximum time the head waits for a worker to start accepting connections.
pub const MAX_WORKER_WAIT: Duration = Duration::from_secs(300);

/// Delay before the first connection retry, doubled after each failed attempt.
const INITIAL_RETRY_DELAY: Duration = Duration::from_millis(100);

/// Upper bound for the delay between connection retries.
const MAX_RETRY_DELAY: Duration = Duration::from_secs(5);

/// Execution plan for distributed writing to worker nodes via Apache Arrow Flight.
///
/// This execution plan coordinates the distribution of RecordBatches to worker
/// nodes based on worker assignments contained in the data. It reads worker
/// assignments from input batches and sends data to the appropriate worker
/// nodes using Arrow Flight protocol.
///
/// # Architecture
///
/// The distributed writer operates in a head-worker architecture:
/// - Head node executes this plan to coordinate data distribution
/// - Worker nodes receive data via Arrow Flight `do_put` operations
/// - Worker assignments are embedded in the input data as `worker_ids` column
/// - Each batch is sent to the worker specified in its `worker_ids` column
///
/// # Algorithm
///
/// 1. Execute the input execution plan to get RecordBatches
/// 2. For each batch:
///    - Extract worker ID from the `worker_ids` column
///    - Look up worker address in the worker map
///    - Establish Arrow Flight connection to worker
///    - Send batch using `do_put` operation
/// 3. Return empty stream after all batches are distributed
///
/// # Data Flow
///
/// ```text
/// ┌─────────────────┐    ┌─────────────────┐    ┌─────────────────┐
/// │  Input Plan     │───▶│ Distributed     │───▶│  Worker Node 1  │
/// │ (worker tasks)  │    │  WriterExec     │    │  (via Flight)   │
/// └─────────────────┘    └─────────────────┘    └─────────────────┘
///                                 │
///                                 ├──────────────────────▶│  Worker Node 2  │
///                                 │                       │  (via Flight)   │
///                                 │                       └─────────────────┘
///                                 │
///                                 └──────────────────────▶│  Worker Node N  │
///                                                         │  (via Flight)   │
///                                                         └─────────────────┘
/// ```
///
/// # Worker Assignment Format
///
/// Input batches must contain a `worker_ids` column with:
/// - Data type: UInt64
/// - Contains worker node identifier for each batch
/// - Used to lookup worker address in the worker map
///
/// # Error Handling
///
/// The execution plan handles various error conditions:
/// - Network failures during Flight connections
/// - Missing worker IDs in input batches
/// - Worker nodes not found in worker map
/// - Flight protocol errors during data transmission
///
/// # Performance Considerations
///
/// - Establishes new Flight connections for each batch (stateless)
/// - Uses configurable timeouts for connection and data transfer
/// - Processes batches sequentially to avoid overwhelming workers
/// - Memory efficient: streams data without buffering entire dataset
///
/// # See Also
///
/// - [`ExecutorClient`]: Arrow Flight client for worker communication
/// - [`send_record_batch`]: Function that performs the actual data distribution
/// - [`DataFileTableExec`]: Typical input execution plan that provides worker assignments
#[derive(Debug, Clone)]
pub struct DistributedWriterExec {
    input: Arc<dyn ExecutionPlan>,
    worker_map: Arc<HashMap<String, String>>,
    schema: SchemaRef,
    plan_properties: Arc<PlanProperties>,
    config: Arc<CacheConfig>,
}

impl DisplayAs for DistributedWriterExec {
    fn fmt_as(&self, t: DisplayFormatType, f: &mut Formatter) -> std::fmt::Result {
        match t {
            DisplayFormatType::Default | DisplayFormatType::Verbose => {
                write!(
                    f,
                    "DistributedWriterExec: workers={}",
                    self.worker_map.len()
                )
            }
            DisplayFormatType::TreeRender => {
                write!(f, "workers={}", self.worker_map.len())
            }
        }
    }
}

impl DistributedWriterExec {
    pub fn new(
        input: Arc<dyn ExecutionPlan>,
        worker_map: Arc<HashMap<String, String>>,
        schema: SchemaRef,
        num_partitions: usize,
        config: Arc<CacheConfig>,
    ) -> Self {
        // TODO:// revisit plan_properties
        let eq_properties = EquivalenceProperties::new(schema.clone());
        let plan_properties = Arc::new(PlanProperties::new(
            eq_properties,                                     // Equivalence Properties
            Partitioning::UnknownPartitioning(num_partitions), // Output Partitioning
            EmissionType::Both,
            Boundedness::Bounded, // Execution Mode
        ));
        Self {
            input,
            worker_map,
            schema,
            plan_properties,
            config,
        }
    }
}

impl ExecutionPlan for DistributedWriterExec {
    fn name(&self) -> &str {
        "DistributedWriterExec"
    }

    fn as_any(&self) -> &dyn Any {
        self
    }

    fn properties(&self) -> &Arc<PlanProperties> {
        &self.plan_properties
    }

    fn children(&self) -> Vec<&Arc<dyn ExecutionPlan + 'static>> {
        vec![]
    }

    fn with_new_children(
        self: Arc<Self>,
        _children: Vec<Arc<dyn ExecutionPlan>>,
    ) -> Result<Arc<dyn ExecutionPlan>> {
        Ok(self)
    }

    fn execute(
        &self,
        _partition: usize,
        _context: Arc<TaskContext>,
    ) -> Result<SendableRecordBatchStream> {
        info!("In partition: {_partition}");
        //let addr = self.worker_map.get(&_partition.to_string()).unwrap().clone();
        let stream = futures::stream::once(send_record_batch(
            self.input.clone(),
            _context,
            _partition,
            self.worker_map.clone(),
            self.config.clone(),
        ))
        .try_flatten();
        Ok(Box::pin(RecordBatchStreamAdapter::new(
            self.schema.clone(),
            stream,
        )))
    }
}

pub async fn send_record_batch(
    input: Arc<dyn ExecutionPlan>,
    _context: Arc<TaskContext>,
    _partition: usize,
    worker_map: Arc<HashMap<String, String>>,
    config: Arc<CacheConfig>,
) -> Result<SendableRecordBatchStream> {
    info!("Executing batch of partition: {_partition}");
    let mut stream = match input.execute(_partition, _context) {
        Err(e) => {
            let err = e.to_string();
            error!("Stopping execution: error executing input: {err}");
            return exec_err!("Error with executing input plan in distributedExec");
        }
        Ok(stream) => stream,
    };

    while let Some(item) = stream.next().await {
        match item {
            Ok(rb) => {
                // A worker that was assigned no data files produces an empty batch,
                // which carries no worker id to route on. Those workers are told that
                // they own nothing by `Distributor::assign_empty_partitions`.
                if rb.num_rows() == 0 {
                    continue;
                }
                info!("sending rb :{:?}", rb);
                let worker_ids = rb.column_by_name("worker_ids").ok_or_else(|| {
                    DataFusionError::Execution("worker_ids column not found".to_string())
                })?;
                let worker_id = if let DataType::UInt64 = worker_ids.data_type() {
                    let list_array = worker_ids
                        .as_any()
                        .downcast_ref::<UInt64Array>()
                        .ok_or_else(|| {
                            DataFusionError::Execution(
                                "Failed to downcast to UInt64Array".to_string(),
                            )
                        })?;
                    let values = list_array.values();
                    values.first().ok_or_else(|| {
                        DataFusionError::Execution("No worker ID found".to_string())
                    })?
                } else {
                    return exec_err!("Expected UInt64 DataType");
                };
                info!("Sending batch of partition: {_partition}");
                let addr = worker_map.get(&worker_id.to_string()).ok_or_else(|| {
                    DataFusionError::Execution(format!(
                        "Worker {} not found in worker map",
                        worker_id
                    ))
                })?;
                let mut client =
                    ExecutorClient::try_new(addr, config.connect_timeout, MAX_WORKER_WAIT).await?;
                let _ = client.send_batch(rb.schema(), vec![Ok(rb)]).await;
            }
            Err(error) => {
                let err = error.to_string();
                error!("Stopping execution: {err}");
                return exec_err!("error sending batch");
            }
        }
    }
    Ok(Box::pin(EmptyRecordBatchStream::new(input.schema())))
}

/// Arrow Flight client for communicating with worker nodes.
///
/// This client provides a high-level interface for sending RecordBatches to
/// worker nodes using the Arrow Flight protocol. It handles connection
/// establishment, data encoding, and error handling.
///
/// # Connection Management
///
/// - Establishes connections with configurable timeouts
/// - Uses connection pooling for efficient resource usage
/// - Handles connection failures gracefully
/// - Supports both connection and request timeouts
///
/// # Data Transfer
///
/// - Encodes RecordBatches using Arrow Flight format
/// - Sends data via `do_put` operations
/// - Handles streaming large datasets efficiently
/// - Provides error handling for transmission failures
///
/// # Performance Characteristics
///
/// - Connection timeout: 20 seconds
/// - Request timeout: 60 seconds
/// - Streaming data transfer for memory efficiency
/// - Connection attempts are retried with exponential backoff while a worker starts
///
/// # See Also
///
/// - [`DistributedWriterExec`]: The execution plan that uses this client
/// - [`send_record_batch`]: Function that coordinates batch distribution
pub struct ExecutorClient {
    flight_client: FlightClient,
}

impl ExecutorClient {
    /// Connects to the worker at `addr`, retrying until it accepts the connection.
    ///
    /// The head can start before its workers are resolvable or listening, so failed
    /// attempts are retried for up to `max_wait`. `connect_timeout` bounds each
    /// attempt. The last connection error is returned once `max_wait` is used up.
    pub async fn try_new(
        addr: &String,
        connect_timeout: Duration,
        max_wait: Duration,
    ) -> Result<Self> {
        info!("Connecting to {}", addr);
        let endpoint = tonic::transport::Endpoint::new(addr.clone())
            .map_err(|e| DataFusionError::Execution(format!("Failed to create endpoint: {}", e)))?
            .connect_timeout(connect_timeout)
            .timeout(Duration::from_secs(60)); //TODO: fix timeout to not allowing closing connection

        let deadline = Instant::now() + max_wait;
        let mut retry_delay = INITIAL_RETRY_DELAY;
        let connection = loop {
            match endpoint.connect().await {
                Ok(connection) => break connection,
                Err(e) => {
                    let remaining = deadline.saturating_duration_since(Instant::now());
                    if remaining.is_zero() {
                        return Err(DataFusionError::Execution(format!("{e:?}")));
                    }
                    let delay = retry_delay.min(remaining);
                    warn!("Failed to connect to {addr}, retrying in {delay:?}: {e:?}");
                    sleep(delay).await;
                    retry_delay = (retry_delay * 2).min(MAX_RETRY_DELAY);
                }
            }
        };
        let flight_client = FlightClient::new(connection);
        info!("Connected to {}", addr);

        Ok(Self { flight_client })
    }

    pub async fn send_batch(
        &mut self,
        schema: SchemaRef,
        record_batches: Vec<arrow_flight::error::Result<RecordBatch>>,
    ) -> Result<SendableRecordBatchStream> {
        let flight_data_stream = FlightDataEncoderBuilder::new()
            .build(futures::stream::iter(record_batches.into_iter()));
        self.flight_client
            .do_put(flight_data_stream)
            .await
            .map_err(|e| DataFusionError::Execution(format!("Error sending batch: {e:?}")))?
            .try_collect::<Vec<_>>()
            .await
            .map_err(|e| DataFusionError::Execution(format!("Error calling do_put: {}", e)))?;
        Ok(Box::pin(EmptyRecordBatchStream::new(schema)))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::config::DatasetConfig;
    use arrow::array::ArrayRef;
    use arrow_schema::{Field, Schema};
    use datafusion::datasource::memory::MemorySourceConfig;
    use datafusion::prelude::SessionContext;
    use tokio::net::TcpListener;

    fn test_config() -> Arc<CacheConfig> {
        Arc::new(CacheConfig {
            dataset: DatasetConfig {
                metadata_loc: String::new(),
                schema_name: String::new(),
                table_name: String::new(),
            },
            connect_timeout: Duration::from_secs(1),
        })
    }

    fn assignment_schema() -> SchemaRef {
        Arc::new(Schema::new(vec![Field::new(
            "worker_ids",
            DataType::UInt64,
            false,
        )]))
    }

    /// A worker that was assigned no data files produces an empty batch. Routing on
    /// it used to fail the whole partition with "No worker ID found", which aborted
    /// the stream before any batch queued behind it could be delivered.
    #[tokio::test]
    async fn test_send_record_batch_skips_empty_batches() -> Result<()> {
        let schema = assignment_schema();
        let empty = RecordBatch::new_empty(schema.clone());
        let input = MemorySourceConfig::try_new_exec(&[vec![empty]], schema.clone(), None)?;

        let ctx = SessionContext::new();
        let stream = send_record_batch(
            input,
            ctx.task_ctx(),
            0,
            Arc::new(HashMap::new()),
            test_config(),
        )
        .await?;

        let batches: Vec<RecordBatch> = stream.try_collect().await?;
        assert!(batches.is_empty());
        Ok(())
    }

    /// A non-empty batch still has to be routed, and an unknown worker id is still
    /// an error rather than something to skip over.
    #[tokio::test]
    async fn test_send_record_batch_rejects_unknown_worker() -> Result<()> {
        let schema = assignment_schema();
        let worker_ids: ArrayRef = Arc::new(UInt64Array::from(vec![7]));
        let batch = RecordBatch::try_new(schema.clone(), vec![worker_ids])?;
        let input = MemorySourceConfig::try_new_exec(&[vec![batch]], schema.clone(), None)?;

        let ctx = SessionContext::new();
        let result = send_record_batch(
            input,
            ctx.task_ctx(),
            0,
            Arc::new(HashMap::new()),
            test_config(),
        )
        .await;

        assert!(result.is_err());
        Ok(())
    }

    /// Reserves a local port and releases it, so nothing is listening there.
    async fn unused_local_port() -> std::io::Result<u16> {
        let listener = TcpListener::bind("127.0.0.1:0").await?;
        Ok(listener.local_addr()?.port())
    }

    /// The head can start before its workers do, so a worker that begins listening
    /// after the first attempt must still be reached.
    #[tokio::test]
    async fn test_try_new_waits_for_late_worker() -> Result<()> {
        let port = unused_local_port().await?;
        let worker = tokio::spawn(async move {
            tokio::time::sleep(Duration::from_millis(500)).await;
            let listener = TcpListener::bind(("127.0.0.1", port)).await?;
            listener.accept().await
        });

        let client = ExecutorClient::try_new(
            &format!("grpc://127.0.0.1:{port}"),
            Duration::from_secs(1),
            Duration::from_secs(10),
        )
        .await;

        assert!(
            client.is_ok(),
            "late worker not reached: {:?}",
            client.err()
        );
        worker.abort();
        Ok(())
    }

    /// A worker that never starts must surface an error once the wait is used up,
    /// rather than blocking the head forever.
    #[tokio::test]
    async fn test_try_new_gives_up_on_missing_worker() -> Result<()> {
        let port = unused_local_port().await?;
        let max_wait = Duration::from_secs(1);

        let start = Instant::now();
        let client = ExecutorClient::try_new(
            &format!("grpc://127.0.0.1:{port}"),
            Duration::from_secs(1),
            max_wait,
        )
        .await;

        assert!(client.is_err());
        assert!(start.elapsed() >= max_wait, "gave up before max_wait");
        assert!(
            start.elapsed() < max_wait * 5,
            "kept retrying past max_wait"
        );
        Ok(())
    }

    /// Waiting cannot fix a malformed address, so it must fail without retrying.
    #[tokio::test]
    async fn test_try_new_rejects_invalid_address_immediately() {
        let start = Instant::now();
        let client = ExecutorClient::try_new(
            &"not a valid uri".to_string(),
            Duration::from_secs(1),
            Duration::from_secs(10),
        )
        .await;

        assert!(client.is_err());
        assert!(start.elapsed() < Duration::from_secs(1));
    }
}
