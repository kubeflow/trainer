# Copyright The Kubeflow Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

from dataclasses import dataclass, field
from typing import Optional


# Configuration for the HuggingFace dataset initializer.
# TODO (andreyvelich): Discuss how to keep these configurations is sync with Kubeflow SDK types.
@dataclass
class HuggingFaceDatasetInitializer:
    storage_uri: str
    ignore_patterns: Optional[list[str]] = None
    access_token: Optional[str] = None


# Configuration for the S3 dataset initializer.
@dataclass
class S3DatasetInitializer:
    storage_uri: str
    ignore_patterns: Optional[list[str]] = None
    endpoint: Optional[str] = None
    access_key_id: Optional[str] = None
    secret_access_key: Optional[str] = None
    region: Optional[str] = None
    role_arn: Optional[str] = None


# Configuration for the HuggingFace model initializer.
@dataclass
class HuggingFaceModelInitializer:
    storage_uri: str
    ignore_patterns: Optional[list[str]] = field(
        default_factory=lambda: ["*.msgpack", "*.h5", "*.bin", "*.pt", "*.pth"]
    )
    access_token: Optional[str] = None


# Configuration for the S3 model initializer.
@dataclass
class S3ModelInitializer:
    storage_uri: str
    ignore_patterns: Optional[list[str]] = field(
        default_factory=lambda: ["*.msgpack", "*.h5", "*.bin", "*.pt", "*.pth"]
    )
    endpoint: Optional[str] = None
    access_key_id: Optional[str] = None
    secret_access_key: Optional[str] = None
    region: Optional[str] = None
    role_arn: Optional[str] = None


# Configuration for the cache dataset initializer.
@dataclass
class CacheDatasetInitializer:
    storage_uri: str
    train_job_name: str
    cache_image: str
    iam_role: str
    metadata_loc: str
    cluster_size: str = "3"
    head_cpu: str = "1"
    head_mem: str = "1Gi"
    worker_cpu: str = "2"
    worker_mem: str = "2Gi"
    readiness_initial_delay_seconds: str = "5"
    readiness_period_seconds: str = "10"
    readiness_timeout_seconds: str = "5"
    readiness_failure_threshold: str = "3"



# Configuration for the Kaggle dataset initializer.
# Kaggle does not support ignore_patterns: kagglehub downloads whole resources.
@dataclass
class KaggleDatasetInitializer:
    storage_uri: str
    access_token: Optional[str] = None


# Configuration for the Kaggle model initializer.
# Kaggle does not support ignore_patterns: kagglehub downloads whole resources.
@dataclass
class KaggleModelInitializer:
    storage_uri: str
    access_token: Optional[str] = None


# Configuration for the HTTP dataset initializer.
@dataclass
class HTTPDatasetInitializer:
    storage_uri: str
    ignore_patterns: Optional[list[str]] = None


# Configuration for the HTTP model initializer.
@dataclass
class HTTPModelInitializer:
    storage_uri: str
    ignore_patterns: Optional[list[str]] = field(
        default_factory=lambda: ["*.msgpack", "*.h5", "*.bin", "*.pt", "*.pth"]
    )

