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

import logging
from urllib.parse import urlparse

import huggingface_hub

import pkg.initializers.types.types as types
import pkg.initializers.utils.utils as utils

logging.basicConfig(
    format="%(asctime)s %(levelname)-8s [%(filename)s:%(lineno)d] %(message)s",
    datefmt="%Y-%m-%dT%H:%M:%SZ",
    level=logging.INFO,
)


class HuggingFace(utils.ModelProvider):

    def load_config(self):
        config_dict = utils.get_config_from_env(types.HuggingFaceModelInitializer)
        self.config = types.HuggingFaceModelInitializer(**config_dict)

    def download_model(self):
        storage_uri_parsed = urlparse(self.config.storage_uri)
        # Model id is either "name" or "namespace/name". Ignore Hub page suffixes
        # before selecting the repository components, including for one-part IDs.
        segments = [
            segment
            for segment in [storage_uri_parsed.netloc]
            + storage_uri_parsed.path.split("/")
            if segment
        ]
        tree_index = next(
            (
                index
                for index, segment in enumerate(segments)
                if segment == "tree" and index in (1, 2) and index + 1 < len(segments)
            ),
            None,
        )
        if tree_index is not None:
            segments = segments[:tree_index]
        model_uri = "/".join(segments[:2])
        if not model_uri:
            raise ValueError(
                "Invalid HuggingFace model URI. "
                "Expected hf://<model> or hf://<namespace>/<model>"
            )

        logging.info(f"Downloading model: {model_uri}")
        logging.info("-" * 40)

        if self.config.access_token:
            huggingface_hub.login(self.config.access_token)

        # TODO (andreyvelich): We should consider to follow vLLM approach with allow patterns,
        # including a fallback to *.bin/*.pt/*.pth when a repo has no safetensors.
        # Ref: https://github.com/kubeflow/trainer/pull/2303#discussion_r1815913663
        huggingface_hub.snapshot_download(
            repo_id=model_uri,
            local_dir=utils.MODEL_PATH,
            allow_patterns=["*.json", "*.safetensors", "*.model", "*.txt", "*.gguf"],
            ignore_patterns=self.config.ignore_patterns,
        )

        logging.info("Model has been downloaded")
