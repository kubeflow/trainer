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

import pkg.initializers.utils.utils as utils
from pkg.initializers.dataset.huggingface import HuggingFace


# Test cases for config loading
@pytest.mark.parametrize(
    "test_name, test_config, expected",
    [
        (
            "Full config with token",
            {"storage_uri": "hf://dataset/path", "access_token": "test_token"},
            {
                "storage_uri": "hf://dataset/path",
                "ignore_patterns": None,
                "access_token": "test_token",
            },
        ),
        (
            "Minimal config without token",
            {"storage_uri": "hf://dataset/path"},
            {
                "storage_uri": "hf://dataset/path",
                "ignore_patterns": None,
                "access_token": None,
            },
        ),
    ],
)
def test_load_config(test_name, test_config, expected):
    """Test config loading with different configurations"""
    print(f"Running test: {test_name}")

    huggingface_dataset_instance = HuggingFace()

    with patch.object(utils, "get_config_from_env", return_value=test_config):
        huggingface_dataset_instance.load_config()
        assert huggingface_dataset_instance.config.__dict__ == expected

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Successful download with token",
            {
                "config": {
                    "storage_uri": "hf://username/dataset-name",
                    "ignore_patterns": None,
                    "access_token": "test_token",
                },
                "should_login": True,
                "expected_repo_id": "username/dataset-name",
            },
        ),
        (
            "Successful download without token",
            {
                "config": {
                    "storage_uri": "hf://org/dataset-v1",
                    "ignore_patterns": None,
                    "access_token": None,
                },
                "should_login": False,
                "expected_repo_id": "org/dataset-v1",
            },
        ),
        (
            "Dataset id without a namespace",
            {
                "config": {
                    "storage_uri": "hf://imdb",
                    "ignore_patterns": None,
                    "access_token": None,
                },
                "should_login": False,
                "expected_repo_id": "imdb",
            },
        ),
        (
            "Dataset id with a namespace",
            {
                "config": {
                    "storage_uri": "hf://owner/ds",
                    "ignore_patterns": None,
                    "access_token": None,
                },
                "should_login": False,
                "expected_repo_id": "owner/ds",
            },
        ),
        (
            "Dataset id without a namespace and a trailing slash",
            {
                "config": {
                    "storage_uri": "hf://imdb/",
                    "ignore_patterns": None,
                    "access_token": None,
                },
                "should_login": False,
                "expected_repo_id": "imdb",
            },
        ),
        (
            "Extra path segments are ignored",
            {
                "config": {
                    "storage_uri": "hf://owner/ds/extra",
                    "ignore_patterns": None,
                    "access_token": None,
                },
                "should_login": False,
                "expected_repo_id": "owner/ds",
            },
        ),
        (
            "Trailing slash is ignored",
            {
                "config": {
                    "storage_uri": "hf://owner/ds/",
                    "ignore_patterns": None,
                    "access_token": None,
                },
                "should_login": False,
                "expected_repo_id": "owner/ds",
            },
        ),
        (
            "Empty dataset id is rejected",
            {
                "config": {
                    "storage_uri": "hf://",
                    "ignore_patterns": None,
                    "access_token": None,
                },
                "expected_error": ValueError,
            },
        ),
        (
            "Empty dataset id with extra slashes is rejected",
            {
                "config": {
                    "storage_uri": "hf:///",
                    "ignore_patterns": None,
                    "access_token": None,
                },
                "expected_error": ValueError,
            },
        ),
    ],
)
def test_download_dataset(test_name, test_case):
    """Test dataset download with different configurations"""

    print(f"Running test: {test_name}")

    huggingface_dataset_instance = HuggingFace()
    huggingface_dataset_instance.config = MagicMock(**test_case["config"])

    with patch("huggingface_hub.login") as mock_login, patch(
        "huggingface_hub.resolve_revision"
    ) as mock_resolve, patch("huggingface_hub.snapshot_download") as mock_download:

        if "expected_error" in test_case:
            with pytest.raises(
                test_case["expected_error"], match="Invalid HuggingFace dataset URI"
            ):
                huggingface_dataset_instance.download_dataset()
            mock_login.assert_not_called()
            mock_resolve.assert_not_called()
            mock_download.assert_not_called()
            return

        # Execute download
        huggingface_dataset_instance.download_dataset()

        # Verify login behavior
        if test_case["should_login"]:
            mock_login.assert_called_once_with(test_case["config"]["access_token"])
        else:
            mock_login.assert_not_called()

        # Verify download parameters
        mock_resolve.assert_called_once_with(
            test_case["expected_repo_id"], repo_type="dataset"
        )
        mock_download.assert_called_once_with(
            repo_id=test_case["expected_repo_id"],
            revision=mock_resolve.return_value,
            local_dir=utils.DATASET_PATH,
            repo_type="dataset",
            ignore_patterns=test_case["config"]["ignore_patterns"],
        )
    print("Test execution completed")


@pytest.mark.parametrize(
    "leftover",
    ["data/train-00000.parquet", "lost+found/"],
    ids=["partial", "lost+found"],
)
def test_download_dataset_fails_when_hub_is_unreachable(
    leftover, tmp_path, monkeypatch
):
    """A non-empty destination does not turn an unreachable Hub into a success.

    The container is restarted on the same volume after a failed download, so the
    destination already holds some files when the Hub is still unreachable.
    """
    destination = tmp_path / "dataset"
    path = destination / leftover
    if leftover.endswith("/"):
        path.mkdir(parents=True)
    else:
        path.parent.mkdir(parents=True)
        path.write_bytes(b"rows")
    monkeypatch.setattr(utils, "DATASET_PATH", str(destination))
    monkeypatch.setattr(
        huggingface_hub.constants, "HF_HUB_CACHE", str(tmp_path / "hub")
    )
    monkeypatch.setattr(huggingface_hub.constants, "HF_HUB_OFFLINE", True)

    huggingface_dataset_instance = HuggingFace()
    huggingface_dataset_instance.config = MagicMock(
        storage_uri="hf://owner/ds", ignore_patterns=None, access_token=None
    )

    with pytest.raises(huggingface_hub.errors.RevisionResolutionError):
        huggingface_dataset_instance.download_dataset()
