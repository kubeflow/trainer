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
from pkg.initializers.model.kaggle import Kaggle


# Test cases for config loading
@pytest.mark.parametrize(
    "test_name, test_config, expected",
    [
        (
            "Full config with token",
            {
                "storage_uri": "kaggle://models/google/bert/tensorFlow2/answer-equivalence-bem",
                "access_token": "test_token",
            },
            {
                "storage_uri": "kaggle://models/google/bert/tensorFlow2/answer-equivalence-bem",
                "access_token": "test_token",
            },
        ),
        (
            "Minimal config without token",
            {
                "storage_uri": "kaggle://models/username/model/framework/variation",
            },
            {
                "storage_uri": "kaggle://models/username/model/framework/variation",
                "access_token": None,
            },
        ),
    ],
)
def test_load_config(test_name, test_config, expected):
    """Test config loading with different configurations"""
    print(f"Running test: {test_name}")

    kaggle_model_instance = Kaggle()
    with patch.object(utils, "get_config_from_env", return_value=test_config):
        kaggle_model_instance.load_config()
        assert kaggle_model_instance.config.__dict__ == expected

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Successful model download with token",
            {
                "config": {
                    "storage_uri": "kaggle://models/google/bert/tensorFlow2/answer-equivalence-bem",
                    "access_token": "test_token",
                },
                "should_set_token": True,
                "expected_handle": "google/bert/tensorFlow2/answer-equivalence-bem",
            },
        ),
        (
            "Successful model download without token",
            {
                "config": {
                    "storage_uri": "kaggle://models/username/my-model/pytorch/v1",
                    "access_token": None,
                },
                "should_set_token": False,
                "expected_handle": "username/my-model/pytorch/v1",
            },
        ),
        (
            "Model download with complex path",
            {
                "config": {
                    "storage_uri": "kaggle://models/organization/model-name/tensorflow/production",
                    "access_token": "test_key",
                },
                "should_set_token": True,
                "expected_handle": "organization/model-name/tensorflow/production",
            },
        ),
    ],
)
def test_download_model(test_name, test_case):
    """Test model download with different configurations"""

    print(f"Running test: {test_name}")

    kaggle_model_instance = Kaggle()
    kaggle_model_instance.config = MagicMock(**test_case["config"])

    with patch(
        "pkg.initializers.model.kaggle.kagglehub.model_download"
    ) as mock_download, patch(
        "pkg.initializers.model.kaggle.os.makedirs"
    ) as mock_makedirs, patch.dict(
        "os.environ", {}, clear=True
    ) as mock_env, patch(
        "pkg.initializers.model.kaggle.Kaggle._copy_to_output"
    ) as mock_copy:
        # Mock download to return cache path
        mock_cache_path = "/fake/cache/path"
        mock_download.return_value = mock_cache_path

        # Execute download
        kaggle_model_instance.download_model()

        # Verify token handling
        if test_case["should_set_token"]:
            assert (
                mock_env.get("KAGGLE_API_TOKEN") == test_case["config"]["access_token"]
            )
        else:
            assert "KAGGLE_API_TOKEN" not in mock_env

        # Verify makedirs was called to ensure destination exists
        mock_makedirs.assert_called_once_with(utils.MODEL_PATH, exist_ok=True)

        # Verify download was called with correct parameters
        mock_download.assert_called_once()
        call_args = mock_download.call_args
        assert call_args.kwargs["handle"] == test_case["expected_handle"]

        # Verify copy was called
        mock_copy.assert_called_once_with(mock_cache_path, utils.MODEL_PATH)

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_name, invalid_uri, expected_error",
    [
        (
            "Missing framework and variation",
            "kaggle://models/username/model",
            "Invalid Kaggle model URI",
        ),
        (
            "Missing variation",
            "kaggle://models/username/model/framework",
            "Invalid Kaggle model URI",
        ),
        (
            "Wrong resource type",
            "kaggle://datasets/username/dataset",
            "Invalid Kaggle model URI",
        ),
        (
            "Empty path",
            "kaggle://models",
            "Invalid Kaggle model URI",
        ),
    ],
)
def test_invalid_uri(test_name, invalid_uri, expected_error):
    """Test error handling for invalid URIs"""

    print(f"Running test: {test_name}")

    kaggle_model_instance = Kaggle()
    kaggle_model_instance.config = MagicMock(storage_uri=invalid_uri, access_token=None)

    with pytest.raises(ValueError, match=expected_error):
        kaggle_model_instance.download_model()

    print("Test execution completed")


# Test cases for retry and resume functionality
@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Retry after ConnectionError - Success on second attempt",
            {
                "config": {
                    "storage_uri": "kaggle://models/google/bert/tensorFlow2/answer-equivalence-bem",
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
            "Retry after Timeout - Success on third attempt",
            {
                "config": {
                    "storage_uri": "kaggle://models/username/model/pytorch/v1",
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
            "Retry after ChunkedEncodingError - Success on second attempt",
            {
                "config": {
                    "storage_uri": "kaggle://models/org/model-name/tensorflow/prod",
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
            "All retries exhausted - ConnectionError",
            {
                "config": {
                    "storage_uri": "kaggle://models/user/model/framework/variation",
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
            "All retries exhausted - Timeout",
            {
                "config": {
                    "storage_uri": "kaggle://models/user/model/pytorch/v2",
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
                    "storage_uri": "kaggle://models/user/model/framework/var",
                    "access_token": "token",
                },
                "side_effects": [
                    ValueError("Invalid model handle"),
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
                    "storage_uri": "kaggle://models/user/model/framework/var",
                    "access_token": "invalid_token",
                },
                "side_effects": [
                    Exception("401 Unauthorized"),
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

    kaggle_model_instance = Kaggle()
    kaggle_model_instance.config = MagicMock(**test_case["config"])

    with patch(
        "pkg.initializers.model.kaggle.kagglehub.model_download"
    ) as mock_download, patch("pkg.initializers.model.kaggle.os.makedirs"), patch.dict(
        "os.environ", {}, clear=True
    ), patch(
        "pkg.initializers.model.kaggle.time.sleep"
    ) as mock_sleep, patch(
        "pkg.initializers.model.kaggle.Kaggle._copy_to_output"
    ):
        # Setup side effects for mock
        mock_cache_path = "/fake/cache/path"
        side_effects = test_case["side_effects"].copy()

        # For success cases, replace last None with cache path
        if test_case["should_succeed"]:
            side_effects[-1] = mock_cache_path

        mock_download.side_effect = side_effects

        if test_case["should_succeed"]:
            # Should succeed after retries
            kaggle_model_instance.download_model()
            assert mock_download.call_count == test_case["expected_attempts"]
            # Verify sleep was called between retries (attempts - 1 times)
            assert mock_sleep.call_count == test_case["expected_attempts"] - 1
        else:
            # Should fail after all retries or immediately for non-retryable errors
            with pytest.raises(test_case["expected_exception"]):
                kaggle_model_instance.download_model()
            assert mock_download.call_count == test_case["expected_attempts"]
            # For retryable errors, verify sleep was called
            if test_case["expected_attempts"] > 1:
                assert mock_sleep.call_count == test_case["expected_attempts"] - 1

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Verify exponential backoff timing",
            {
                "config": {
                    "storage_uri": "kaggle://models/user/model/framework/var",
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
            "Verify backoff with all retries exhausted",
            {
                "config": {
                    "storage_uri": "kaggle://models/user/model/pytorch/v1",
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

    kaggle_model_instance = Kaggle()
    kaggle_model_instance.config = MagicMock(**test_case["config"])

    with patch(
        "pkg.initializers.model.kaggle.kagglehub.model_download"
    ) as mock_download, patch("pkg.initializers.model.kaggle.os.makedirs"), patch.dict(
        "os.environ", {}, clear=True
    ), patch(
        "pkg.initializers.model.kaggle.time.sleep"
    ) as mock_sleep, patch(
        "pkg.initializers.model.kaggle.Kaggle._copy_to_output"
    ):
        mock_cache_path = "/fake/cache/path"
        side_effects = test_case["side_effects"].copy()

        # Last call should return cache path if successful
        if side_effects[-1] is None:
            side_effects[-1] = mock_cache_path

        mock_download.side_effect = side_effects

        try:
            kaggle_model_instance.download_model()
        except (requests.exceptions.ConnectionError, requests.exceptions.Timeout):
            pass  # Expected for exhausted retries

        # Verify sleep was called with correct backoff times
        mock_sleep.assert_has_calls(test_case["expected_sleep_calls"])
        assert mock_sleep.call_count == len(test_case["expected_sleep_calls"])

    print("Test execution completed")


def test_resume_message_in_logs():
    """Test that retry logs mention automatic resume"""

    kaggle_model_instance = Kaggle()
    kaggle_model_instance.config = MagicMock(
        storage_uri="kaggle://models/user/model/framework/var", access_token="token"
    )

    with patch(
        "pkg.initializers.model.kaggle.kagglehub.model_download"
    ) as mock_download, patch("pkg.initializers.model.kaggle.os.makedirs"), patch.dict(
        "os.environ", {}, clear=True
    ), patch(
        "pkg.initializers.model.kaggle.time.sleep"
    ), patch(
        "pkg.initializers.model.kaggle.logging"
    ) as mock_logging, patch(
        "pkg.initializers.model.kaggle.Kaggle._copy_to_output"
    ):
        mock_download.side_effect = [
            requests.exceptions.ConnectionError("Network error"),
            "/fake/cache/path",  # Success with cache path
        ]

        kaggle_model_instance.download_model()

        # Verify that warning log mentions resume
        warning_calls = [
            call_args
            for call_args in mock_logging.warning.call_args_list
            if "Partial downloads will be automatically resumed" in str(call_args)
        ]
        assert len(warning_calls) > 0, "Resume message not found in warning logs"
