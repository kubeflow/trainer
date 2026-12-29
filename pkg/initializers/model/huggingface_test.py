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

from unittest.mock import MagicMock, patch

import huggingface_hub
import pytest
from huggingface_hub.utils import filter_repo_objects

import pkg.initializers.utils.utils as utils
from pkg.initializers.model.huggingface import HuggingFace


# Test cases for config loading
@pytest.mark.parametrize(
    "test_name, test_config, expected",
    [
        (
            "Full config with token",
            {"storage_uri": "hf://model/path", "access_token": "test_token"},
            {
                "storage_uri": "hf://model/path",
                "ignore_patterns": ["*.msgpack", "*.h5", "*.bin", "*.pt", "*.pth"],
                "access_token": "test_token",
            },
        ),
        (
            "Minimal config without token",
            {"storage_uri": "hf://model/path"},
            {
                "storage_uri": "hf://model/path",
                "ignore_patterns": ["*.msgpack", "*.h5", "*.bin", "*.pt", "*.pth"],
                "access_token": None,
            },
        ),
    ],
)
def test_load_config(test_name, test_config, expected):
    """Test config loading with different configurations"""
    print(f"Running test: {test_name}")

    huggingface_model_instance = HuggingFace()
    with patch.object(utils, "get_config_from_env", return_value=test_config):
        huggingface_model_instance.load_config()
        assert huggingface_model_instance.config.__dict__ == expected

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Successful download with token",
            {
                "config": {
                    "storage_uri": "hf://username/model-name",
                    "ignore_patterns": ["*.msgpack", "*.h5", "*.bin", "*.pt", "*.pth"],
                    "access_token": "test_token",
                },
                "should_login": True,
                "expected_repo_id": "username/model-name",
            },
        ),
        (
            "Successful download without token",
            {
                "config": {
                    "storage_uri": "hf://org/model-v1",
                    "ignore_patterns": ["*.msgpack", "*.h5", "*.bin", "*.pt", "*.pth"],
                    "access_token": None,
                },
                "should_login": False,
                "expected_repo_id": "org/model-v1",
            },
        ),
        (
            "Keeps chat_template.jinja and versioned tokenizer.model files",
            {
                "config": {
                    "storage_uri": "hf://openai/gpt-oss-20b",
                    "ignore_patterns": ["*.msgpack", "*.h5", "*.bin", "*.pt", "*.pth"],
                    "access_token": None,
                },
                "should_login": False,
                "expected_repo_id": "openai/gpt-oss-20b",
                "repo_files": [
                    "config.json",
                    "tokenizer.json",
                    "tokenizer_config.json",
                    "tokenizer.model.v3",
                    "chat_template.jinja",
                    "model-00001-of-00002.safetensors",
                    "pytorch_model.bin",
                ],
                "expected_kept": ["chat_template.jinja", "tokenizer.model.v3"],
                "expected_dropped": ["pytorch_model.bin"],
            },
        ),
    ],
)
def test_download_model(test_name, test_case):
    """Test model download with different configurations"""

    print(f"Running test: {test_name}")

    huggingface_model_instance = HuggingFace()
    huggingface_model_instance.config = MagicMock(**test_case["config"])

    with patch("huggingface_hub.login") as mock_login, patch(
        "huggingface_hub.resolve_revision"
    ) as mock_resolve, patch("huggingface_hub.snapshot_download") as mock_download:

        # Execute download
        huggingface_model_instance.download_model()

        # Verify login behavior
        if test_case["should_login"]:
            mock_login.assert_called_once_with(test_case["config"]["access_token"])
        else:
            mock_login.assert_not_called()

        # Verify download parameters
        mock_resolve.assert_called_once_with(test_case["expected_repo_id"])
        mock_download.assert_called_once_with(
            repo_id=test_case["expected_repo_id"],
            revision=mock_resolve.return_value,
            local_dir=utils.MODEL_PATH,
            allow_patterns=[
                "*.json",
                "*.safetensors",
                "*.model",
                "tokenizer.model.*",
                "*.txt",
                "*.gguf",
                "*.jinja",
            ],
            ignore_patterns=test_case["config"]["ignore_patterns"],
        )

        # Verify which repo files the real allow and ignore lists keep
        if "repo_files" in test_case:
            kwargs = mock_download.call_args.kwargs
            kept = list(
                filter_repo_objects(
                    test_case["repo_files"],
                    allow_patterns=kwargs["allow_patterns"],
                    ignore_patterns=kwargs["ignore_patterns"],
                )
            )
            for name in test_case["expected_kept"]:
                assert name in kept
            for name in test_case["expected_dropped"]:
                assert name not in kept
    print("Test execution completed")


def test_download_model_fails_when_hub_is_unreachable(tmp_path, monkeypatch):
    """A non-empty destination does not turn an unreachable Hub into a success.

    The container is restarted on the same volume after a failed download, so the
    destination already holds some files when the Hub is still unreachable.
    """
    destination = tmp_path / "model"
    destination.mkdir()
    (destination / "model-00001-of-00002.safetensors").write_bytes(b"weights")
    monkeypatch.setattr(utils, "MODEL_PATH", str(destination))
    monkeypatch.setattr(
        huggingface_hub.constants, "HF_HUB_CACHE", str(tmp_path / "hub")
    )
    monkeypatch.setattr(huggingface_hub.constants, "HF_HUB_OFFLINE", True)

    huggingface_model_instance = HuggingFace()
    huggingface_model_instance.config = MagicMock(
        storage_uri="hf://owner/model", ignore_patterns=None, access_token=None
    )

    with pytest.raises(huggingface_hub.errors.RevisionResolutionError):
        huggingface_model_instance.download_model()
