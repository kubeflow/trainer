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

use std::env;
use tracing::info;
use tracing_subscriber;

use kubeflow_data_cache::head;

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    tracing_subscriber::fmt().init();

    let args: Vec<String> = std::env::args().collect();
    info!("Arguments passed to head: {:?}", &args[1..]);

    let mut rpc_hosts = Vec::new();

    if env::var("RUNTIME_ENV").is_ok() {
        rpc_hosts.push(format!("{}:{}", "localhost", "50052"));
        rpc_hosts.push(format!("{}:{}", "localhost", "50053"));
    } else {
        let lws_leader_address = env::var("LWS_LEADER_ADDRESS")?;
        let lws_size: i32 = env::var("LWS_GROUP_SIZE")?.parse()?;
        let rpc_port = 50051;

        let service_tokens: Vec<&str> = lws_leader_address.split('.').collect();

        for i in 1..lws_size {
            let host = format!(
                "{}-{}.{}",
                service_tokens[0],
                i,
                service_tokens[1..].join(".")
            );

            rpc_hosts.push(format!("{}:{}", host, rpc_port));
        }
    }

    info!("RPC Hosts: {:?}", rpc_hosts);
    let host = args.get(1).ok_or("Missing host argument")?;
    let port = args.get(2).ok_or("Missing port argument")?;
    head::head_service::run(host, port, rpc_hosts).await
}
