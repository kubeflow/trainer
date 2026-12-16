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

import os
import runpy

import pytest
from conftest import verify_downloaded_files

import pkg.initializers.utils.utils as utils


class TestModelIntegration:
    """Integration tests for model initialization"""

    @pytest.fixture(autouse=True)
    def setup_teardown(self, setup_temp_path):
        self.temp_dir = setup_temp_path("MODEL_PATH")

    @pytest.mark.parametrize(
        "test_name, provider, test_case",
        [
            # Public HuggingFace model test
            (
                "HuggingFace - Public model",
                "huggingface",
                {
                    "storage_uri": "hf://hf-internal-testing/tiny-random-bert",
                    "access_token": None,
                    "expected_files": [
                        "config.json",
                        "model.safetensors",
                        "tokenizer.json",
                        "tokenizer_config.json",
                    ],
                    "expected_error": None,
                },
            ),
            (
                "HuggingFace - Invalid model",
                "huggingface",
                {
                    "storage_uri": "hf://invalid/nonexistent-model",
                    "access_token": None,
                    "expected_files": None,
                    "expected_error": Exception,
                },
            ),
            (
                "HuggingFace - Login failure",
                "huggingface",
                {
                    "storage_uri": "hf://hf-internal-testing/tiny-random-bert",
                    "access_token": "invalid token",
                    "expected_files": None,
                    "expected_error": Exception,
                },
            ),
            # Public Kaggle model test
            pytest.param(
                "Kaggle - Public model",
                "kaggle",
                {
                    "storage_uri": (
                        "kaggle://models/google/bert/tensorFlow2/"
                        "uncased-l-12-h-768-a-12"
                    ),
                    "access_token": os.getenv("KAGGLE_API_TOKEN"),
                    "expected_files": [
                        "assets",
                        "keras_metadata.pb",
                        "saved_model.pb",
                        "variables",
                    ],
                    "expected_error": None,
                },
                marks=pytest.mark.skipif(
                    not os.getenv("KAGGLE_API_TOKEN"),
                    reason="KAGGLE_API_TOKEN not set",
                ),
            ),
            pytest.param(
                "Kaggle - Invalid model",
                "kaggle",
                {
                    "storage_uri": (
                        "kaggle://models/invalid/nonexistent-model/"
                        "tensorFlow2/default"
                    ),
                    "access_token": os.getenv("KAGGLE_API_TOKEN"),
                    "expected_files": None,
                    "expected_error": Exception,
                },
                marks=pytest.mark.skipif(
                    not os.getenv("KAGGLE_API_TOKEN"),
                    reason="KAGGLE_API_TOKEN not set",
                ),
            ),
        ],
    )
    def test_model_download(self, test_name, provider, test_case):
        """Test end-to-end model download for different providers"""
        print(f"Running Integration test for {provider}: {test_name}")

        # Setup environment variables based on test case
        os.environ[utils.STORAGE_URI_ENV] = test_case["storage_uri"]
        expected_files = test_case.get("expected_files")

        # Handle token/credentials
        if test_case.get("access_token"):
            os.environ["ACCESS_TOKEN"] = test_case["access_token"]

        # Run the main script
        if test_case["expected_error"]:
            with pytest.raises(test_case["expected_error"]):
                runpy.run_module("pkg.initializers.model.__main__", run_name="__main__")
        else:
            runpy.run_module("pkg.initializers.model.__main__", run_name="__main__")
            verify_downloaded_files(self.temp_dir, expected_files)

        print("Test execution completed")
