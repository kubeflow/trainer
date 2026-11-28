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

import pytest

from pkg.initializers.model.__main__ import main


@pytest.mark.parametrize(
    "test_name, test_case",
    [
        (
            "Successful download with HuggingFace provider",
            {
                "storage_uri": "hf://model/path",
                "access_token": "test_token",
                "expected_error": None,
            },
        ),
        (
            "Successful download with S3 provider",
            {
                "storage_uri": "s3://model/path",
                "expected_error": None,
            },
        ),
        (
            "Successful download with Kaggle provider",
            {
                "storage_uri": "kaggle://models/username/model/framework/variation",
                "access_token": "kaggle_token",
                "expected_error": None,
            },
        ),
        (
            "Successful download with HTTP provider",
            {
                "storage_uri": "http://example.com/model.bin",
                "expected_error": None,
            },
        ),
        (
            "Successful download with HTTPS provider",
            {
                "storage_uri": "https://example.com/models/bert.safetensors",
                "expected_error": None,
            },
        ),
        (
            "Missing storage URI environment variable",
            {
                "storage_uri": None,
                "access_token": None,
                "expected_error": Exception,
            },
        ),
        (
            "Invalid storage URI scheme",
            {
                "storage_uri": "invalid://model/path",
                "access_token": None,
                "expected_error": Exception,
            },
        ),
    ],
)
def test_model_main(test_name, test_case, mock_env_vars):
    """Test main script with different scenarios"""
    print(f"Running test: {test_name}")

    # Setup mock environment variables
    env_vars = {
        "STORAGE_URI": test_case["storage_uri"],
        "ACCESS_TOKEN": test_case.get("access_token"),
    }
    mock_env_vars(**env_vars)

    # Setup mock instances
    mock_hf_instance = MagicMock()
    mock_s3_instance = MagicMock()
    mock_kaggle_instance = MagicMock()
    mock_http_instance = MagicMock()

    with patch(
        "pkg.initializers.model.__main__.HuggingFace",
        return_value=mock_hf_instance,
    ) as mock_hf, patch(
        "pkg.initializers.model.__main__.S3",
        return_value=mock_s3_instance,
    ) as mock_s3, patch(
        "pkg.initializers.model.__main__.Kaggle",
        return_value=mock_kaggle_instance,
    ) as mock_kaggle, patch(
        "pkg.initializers.model.http.HTTP",
        return_value=mock_http_instance,
    ) as mock_http:

        # Execute test
        if test_case["expected_error"]:
            with pytest.raises(test_case["expected_error"]):
                main()
        else:
            main()

            # Verify appropriate provider instance methods were called
            if test_case["storage_uri"] and test_case["storage_uri"].startswith(
                "hf://"
            ):
                mock_hf_instance.load_config.assert_called_once()
                mock_hf_instance.download_model.assert_called_once()
                mock_hf.assert_called_once()
            elif test_case["storage_uri"] and test_case["storage_uri"].startswith(
                "s3://"
            ):
                mock_s3_instance.load_config.assert_called_once()
                mock_s3_instance.download_model.assert_called_once()
                mock_s3.assert_called_once()
            elif test_case["storage_uri"] and test_case["storage_uri"].startswith(
                "kaggle://"
            ):
                mock_kaggle_instance.load_config.assert_called_once()
                mock_kaggle_instance.download_model.assert_called_once()
                mock_kaggle.assert_called_once()
            elif test_case["storage_uri"] and (
                test_case["storage_uri"].startswith("http://")
                or test_case["storage_uri"].startswith("https://")
            ):
                mock_http_instance.load_config.assert_called_once()
                mock_http_instance.download_model.assert_called_once()
                mock_http.assert_called_once()
>>>>>>> ee8e9681 (feat(initializer): add HTTP/HTTPS storage provider with OpenDAL)

    print("Test execution completed")
