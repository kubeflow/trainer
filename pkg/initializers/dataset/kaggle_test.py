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

from unittest.mock import MagicMock, call, patch

import pytest
import requests

import pkg.initializers.utils.utils as utils
from pkg.initializers.dataset.kaggle import Kaggle


# Test cases for config loading
@pytest.mark.parametrize(
    "test_name, test_config, expected",
    [
        (
            "Full config with token",
            {
                "storage_uri": "kaggle://datasets/username/dataset-name",
                "access_token": "test_token",
            },
            {
                "storage_uri": "kaggle://datasets/username/dataset-name",
                "access_token": "test_token",
            },
        ),
        (
            "Minimal config without token",
            {
                "storage_uri": "kaggle://datasets/user/data",
            },
            {
                "storage_uri": "kaggle://datasets/user/data",
                "access_token": None,
            },
        ),
        (
            "Competition config",
            {
                "storage_uri": "kaggle://competitions/digit-recognizer",
                "access_token": "comp_token",
            },
            {
                "storage_uri": "kaggle://competitions/digit-recognizer",
                "access_token": "comp_token",
            },
        ),
    ],
)
def test_load_config(test_name, test_config, expected):
    """Test config loading with different configurations"""
    print(f"Running test: {test_name}")

    kaggle_dataset_instance = Kaggle()
    with patch.object(utils, "get_config_from_env", return_value=test_config):
        kaggle_dataset_instance.load_config()
        assert kaggle_dataset_instance.config.__dict__ == expected

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Successful dataset download with token",
            {
                "config": {
                    "storage_uri": "kaggle://datasets/username/spotify-recommendation",
                    "access_token": "test_token",
                },
                "resource_type": "datasets",
                "should_set_token": True,
                "expected_handle": "username/spotify-recommendation",
            },
        ),
        (
            "Successful dataset download without token",
            {
                "config": {
                    "storage_uri": "kaggle://datasets/org/public-data",
                    "access_token": None,
                },
                "resource_type": "datasets",
                "should_set_token": False,
                "expected_handle": "org/public-data",
            },
        ),
        (
            "Dataset with version",
            {
                "config": {
                    "storage_uri": "kaggle://datasets/user/dataset/versions/1",
                    "access_token": "key123",
                },
                "resource_type": "datasets",
                "should_set_token": True,
                "expected_handle": "user/dataset/versions/1",
            },
        ),
    ],
)
def test_download_dataset(test_name, test_case):
    """Test dataset download with different configurations"""

    print(f"Running test: {test_name}")

    kaggle_dataset_instance = Kaggle()
    kaggle_dataset_instance.config = MagicMock(**test_case["config"])

    with patch(
        "pkg.initializers.dataset.kaggle.kagglehub.dataset_download"
    ) as mock_dataset_download, patch(
        "pkg.initializers.dataset.kaggle.kagglehub.competition_download"
    ) as mock_competition_download, patch(
        "pkg.initializers.dataset.kaggle.os.makedirs"
    ) as mock_makedirs, patch.dict(
        "os.environ", {}, clear=True
    ) as mock_env, patch(
        "pkg.initializers.dataset.kaggle.Kaggle._copy_to_output"
    ) as mock_copy:
        # Mock download function to return cache path
        mock_cache_path = "/fake/cache/path"
        mock_dataset_download.return_value = mock_cache_path
        mock_competition_download.return_value = mock_cache_path

        # Execute download
        kaggle_dataset_instance.download_dataset()

        # Verify token handling
        if test_case["should_set_token"]:
            assert (
                mock_env.get("KAGGLE_API_TOKEN") == test_case["config"]["access_token"]
            )
        else:
            assert "KAGGLE_API_TOKEN" not in mock_env

        # Verify makedirs was called to ensure destination exists
        mock_makedirs.assert_called_once_with(utils.DATASET_PATH, exist_ok=True)

        # Verify correct download function was called
        if test_case["resource_type"] == "datasets":
            mock_dataset_download.assert_called_once()
            call_args = mock_dataset_download.call_args
            assert call_args.kwargs["handle"] == test_case["expected_handle"]
            mock_competition_download.assert_not_called()

        # Verify copy was called
        mock_copy.assert_called_once_with(mock_cache_path, utils.DATASET_PATH)

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Successful competition download with token",
            {
                "config": {
                    "storage_uri": "kaggle://competitions/digit-recognizer",
                    "access_token": "comp_token",
                },
                "resource_type": "competitions",
                "should_set_token": True,
                "expected_competition": "digit-recognizer",
            },
        ),
        (
            "Successful competition download without token",
            {
                "config": {
                    "storage_uri": "kaggle://competitions/titanic",
                    "access_token": None,
                },
                "resource_type": "competitions",
                "should_set_token": False,
                "expected_competition": "titanic",
            },
        ),
    ],
)
def test_download_competition(test_name, test_case):
    """Test competition download with different configurations"""

    print(f"Running test: {test_name}")

    kaggle_dataset_instance = Kaggle()
    kaggle_dataset_instance.config = MagicMock(**test_case["config"])

    with patch(
        "pkg.initializers.dataset.kaggle.kagglehub.dataset_download"
    ) as mock_dataset_download, patch(
        "pkg.initializers.dataset.kaggle.kagglehub.competition_download"
    ) as mock_competition_download, patch(
        "pkg.initializers.dataset.kaggle.os.makedirs"
    ) as mock_makedirs, patch.dict(
        "os.environ", {}, clear=True
    ) as mock_env, patch(
        "pkg.initializers.dataset.kaggle.Kaggle._copy_to_output"
    ) as mock_copy:
        # Mock download function to return cache path
        mock_cache_path = "/fake/cache/path"
        mock_dataset_download.return_value = mock_cache_path
        mock_competition_download.return_value = mock_cache_path

        # Execute download
        kaggle_dataset_instance.download_dataset()

        # Verify token handling
        if test_case["should_set_token"]:
            assert (
                mock_env.get("KAGGLE_API_TOKEN") == test_case["config"]["access_token"]
            )
        else:
            assert "KAGGLE_API_TOKEN" not in mock_env

        # Verify makedirs was called to ensure destination exists
        mock_makedirs.assert_called_once_with(utils.DATASET_PATH, exist_ok=True)

        # Verify correct download function was called
        if test_case["resource_type"] == "competitions":
            mock_competition_download.assert_called_once()
            call_args = mock_competition_download.call_args
            assert call_args.kwargs["handle"] == test_case["expected_competition"]
            mock_dataset_download.assert_not_called()

        # Verify copy was called
        mock_copy.assert_called_once_with(mock_cache_path, utils.DATASET_PATH)

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_name, invalid_uri, expected_error",
    [
        (
            "Missing dataset name",
            "kaggle://datasets/username",
            "Invalid Kaggle dataset URI",
        ),
        (
            "Dataset without dataset name",
            "kaggle://datasets/user",
            "Invalid Kaggle dataset URI",
        ),
        (
            "Invalid resource type",
            "kaggle://models/username/model",
            "Invalid Kaggle resource type",
        ),
        (
            "Unknown resource type",
            "kaggle://foo/bar",
            "Invalid Kaggle resource type",
        ),
        (
            "Empty path",
            "kaggle://datasets",
            "Invalid Kaggle dataset URI",
        ),
        (
            "Unknown resource type notebooks",
            "kaggle://notebooks/username/notebook",
            "Invalid Kaggle resource type",
        ),
    ],
)
def test_invalid_uri(test_name, invalid_uri, expected_error):
    """Test error handling for invalid URIs"""

    print(f"Running test: {test_name}")

    kaggle_dataset_instance = Kaggle()
    kaggle_dataset_instance.config = MagicMock(
        storage_uri=invalid_uri, access_token=None
    )

    with pytest.raises(ValueError, match=expected_error):
        kaggle_dataset_instance.download_dataset()

    print("Test execution completed")


# Test cases for retry and resume functionality
@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Dataset retry after ConnectionError - Success on second attempt",
            {
                "config": {
                    "storage_uri": "kaggle://datasets/username/spotify-data",
                    "access_token": "test_token",
                },
                "side_effects": [
                    requests.exceptions.ConnectionError("Network error"),
                    None,  # Success on second attempt
                ],
                "expected_attempts": 2,
                "should_succeed": True,
            },
        ),
        (
            "Dataset retry after Timeout - Success on third attempt",
            {
                "config": {
                    "storage_uri": "kaggle://datasets/org/public-data",
                    "access_token": None,
                },
                "side_effects": [
                    requests.exceptions.Timeout("Request timed out"),
                    requests.exceptions.Timeout("Request timed out again"),
                    None,  # Success on third attempt
                ],
                "expected_attempts": 3,
                "should_succeed": True,
            },
        ),
        (
            "Competition retry after ChunkedEncodingError - Success",
            {
                "config": {
                    "storage_uri": "kaggle://competitions/titanic",
                    "access_token": "key123",
                },
                "side_effects": [
                    requests.exceptions.ChunkedEncodingError("Connection broken"),
                    None,  # Success on second attempt
                ],
                "expected_attempts": 2,
                "should_succeed": True,
            },
        ),
        (
            "Dataset all retries exhausted - ConnectionError",
            {
                "config": {
                    "storage_uri": "kaggle://datasets/user/dataset",
                    "access_token": "token",
                },
                "side_effects": [
                    requests.exceptions.ConnectionError("Network error 1"),
                    requests.exceptions.ConnectionError("Network error 2"),
                    requests.exceptions.ConnectionError("Network error 3"),
                ],
                "expected_attempts": 3,
                "should_succeed": False,
                "expected_exception": requests.exceptions.ConnectionError,
            },
        ),
        (
            "Competition all retries exhausted - Timeout",
            {
                "config": {
                    "storage_uri": "kaggle://competitions/digit-recognizer",
                    "access_token": None,
                },
                "side_effects": [
                    requests.exceptions.Timeout("Timeout 1"),
                    requests.exceptions.Timeout("Timeout 2"),
                    requests.exceptions.Timeout("Timeout 3"),
                ],
                "expected_attempts": 3,
                "should_succeed": False,
                "expected_exception": requests.exceptions.Timeout,
            },
        ),
        (
            "Non-retryable error - ValueError",
            {
                "config": {
                    "storage_uri": "kaggle://datasets/user/data",
                    "access_token": "token",
                },
                "side_effects": [
                    ValueError("Invalid dataset handle"),
                ],
                "expected_attempts": 1,
                "should_succeed": False,
                "expected_exception": ValueError,
            },
        ),
        (
            "Non-retryable error - Authentication failure",
            {
                "config": {
                    "storage_uri": "kaggle://datasets/user/private-data",
                    "access_token": "invalid_token",
                },
                "side_effects": [
                    Exception("403 Forbidden"),
                ],
                "expected_attempts": 1,
                "should_succeed": False,
                "expected_exception": Exception,
            },
        ),
    ],
)
def test_download_with_retry(test_name, test_case):
    """Test retry logic with various network failure scenarios"""

    print(f"Running test: {test_name}")

    kaggle_dataset_instance = Kaggle()
    kaggle_dataset_instance.config = MagicMock(**test_case["config"])

    with patch(
        "pkg.initializers.dataset.kaggle.kagglehub.dataset_download"
    ) as mock_dataset_download, patch(
        "pkg.initializers.dataset.kaggle.kagglehub.competition_download"
    ) as mock_competition_download, patch(
        "pkg.initializers.dataset.kaggle.os.makedirs"
    ), patch.dict(
        "os.environ", {}, clear=True
    ), patch(
        "pkg.initializers.dataset.kaggle.time.sleep"
    ) as mock_sleep, patch(
        "pkg.initializers.dataset.kaggle.Kaggle._copy_to_output"
    ):
        # Mock cache path return value
        mock_cache_path = "/fake/cache/path"

        # Determine which mock to set side effects on
        if "competitions" in test_case["config"]["storage_uri"]:
            # For success cases, last item should be cache path
            side_effects = test_case["side_effects"].copy()
            if test_case["should_succeed"]:
                side_effects[-1] = mock_cache_path
            mock_competition_download.side_effect = side_effects
            active_mock = mock_competition_download
        else:
            side_effects = test_case["side_effects"].copy()
            if test_case["should_succeed"]:
                side_effects[-1] = mock_cache_path
            mock_dataset_download.side_effect = side_effects
            active_mock = mock_dataset_download

        if test_case["should_succeed"]:
            # Should succeed after retries
            kaggle_dataset_instance.download_dataset()
            assert active_mock.call_count == test_case["expected_attempts"]
            # Verify sleep was called between retries (attempts - 1 times)
            assert mock_sleep.call_count == test_case["expected_attempts"] - 1
        else:
            # Should fail after all retries or immediately for non-retryable errors
            with pytest.raises(test_case["expected_exception"]):
                kaggle_dataset_instance.download_dataset()
            assert active_mock.call_count == test_case["expected_attempts"]
            # For retryable errors, verify sleep was called
            if test_case["expected_attempts"] > 1:
                assert mock_sleep.call_count == test_case["expected_attempts"] - 1

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Dataset verify exponential backoff timing",
            {
                "config": {
                    "storage_uri": "kaggle://datasets/user/data",
                    "access_token": "token",
                },
                "side_effects": [
                    requests.exceptions.ConnectionError("Error 1"),
                    requests.exceptions.ConnectionError("Error 2"),
                    None,  # Success on third attempt
                ],
                "expected_sleep_calls": [
                    call(2.0),  # First backoff: INITIAL_BACKOFF
                    call(4.0),  # Second backoff: 2.0 * BACKOFF_MULTIPLIER
                ],
            },
        ),
        (
            "Competition verify backoff with all retries exhausted",
            {
                "config": {
                    "storage_uri": "kaggle://competitions/titanic",
                    "access_token": None,
                },
                "side_effects": [
                    requests.exceptions.Timeout("Timeout 1"),
                    requests.exceptions.Timeout("Timeout 2"),
                    requests.exceptions.Timeout("Timeout 3"),
                ],
                "expected_sleep_calls": [
                    call(2.0),  # First backoff
                    call(4.0),  # Second backoff
                ],
            },
        ),
    ],
)
def test_exponential_backoff(test_name, test_case):
    """Test that exponential backoff is working correctly"""

    print(f"Running test: {test_name}")

    kaggle_dataset_instance = Kaggle()
    kaggle_dataset_instance.config = MagicMock(**test_case["config"])

    with patch(
        "pkg.initializers.dataset.kaggle.kagglehub.dataset_download"
    ) as mock_dataset_download, patch(
        "pkg.initializers.dataset.kaggle.kagglehub.competition_download"
    ) as mock_competition_download, patch(
        "pkg.initializers.dataset.kaggle.os.makedirs"
    ), patch.dict(
        "os.environ", {}, clear=True
    ), patch(
        "pkg.initializers.dataset.kaggle.time.sleep"
    ) as mock_sleep, patch(
        "pkg.initializers.dataset.kaggle.Kaggle._copy_to_output"
    ):
        # Mock cache path
        mock_cache_path = "/fake/cache/path"

        # Determine which mock to set side effects on
        side_effects = test_case["side_effects"].copy()
        # Last call should return cache path if successful
        if side_effects[-1] is None:
            side_effects[-1] = mock_cache_path

        if "competitions" in test_case["config"]["storage_uri"]:
            mock_competition_download.side_effect = side_effects
        else:
            mock_dataset_download.side_effect = side_effects

        try:
            kaggle_dataset_instance.download_dataset()
        except (requests.exceptions.ConnectionError, requests.exceptions.Timeout):
            pass  # Expected for exhausted retries

        # Verify sleep was called with correct backoff times
        mock_sleep.assert_has_calls(test_case["expected_sleep_calls"])
        assert mock_sleep.call_count == len(test_case["expected_sleep_calls"])

    print("Test execution completed")


def test_resume_message_in_logs():
    """Test that retry logs mention automatic resume"""

    kaggle_dataset_instance = Kaggle()
    kaggle_dataset_instance.config = MagicMock(
        storage_uri="kaggle://datasets/user/data", access_token="token"
    )

    with patch(
        "pkg.initializers.dataset.kaggle.kagglehub.dataset_download"
    ) as mock_download, patch(
        "pkg.initializers.dataset.kaggle.kagglehub.competition_download"
    ), patch(
        "pkg.initializers.dataset.kaggle.os.makedirs"
    ), patch.dict(
        "os.environ", {}, clear=True
    ), patch(
        "pkg.initializers.dataset.kaggle.time.sleep"
    ), patch(
        "pkg.initializers.dataset.kaggle.logging"
    ) as mock_logging, patch(
        "pkg.initializers.dataset.kaggle.Kaggle._copy_to_output"
    ):
        mock_download.side_effect = [
            requests.exceptions.ConnectionError("Network error"),
            "/fake/cache/path",  # Success with cache path
        ]

        kaggle_dataset_instance.download_dataset()

        # Verify that warning log mentions resume
        warning_calls = [
            call_args
            for call_args in mock_logging.warning.call_args_list
            if "Partial downloads will be automatically resumed" in str(call_args)
        ]
        assert len(warning_calls) > 0, "Resume message not found in warning logs"
