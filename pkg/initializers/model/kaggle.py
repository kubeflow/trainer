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
import os
import time
from urllib.parse import urlparse

import kagglehub
import requests

import pkg.initializers.types.types as types
import pkg.initializers.utils.utils as utils

logging.basicConfig(
    format="%(asctime)s %(levelname)-8s [%(filename)s:%(lineno)d] %(message)s",
    datefmt="%Y-%m-%dT%H:%M:%SZ",
    level=logging.INFO,
)


class Kaggle(utils.ModelProvider):
    """Kaggle model provider for downloading models from Kaggle.

    Supports automatic resume of interrupted downloads via kagglehub's built-in
    HTTP Range request mechanism. Partial downloads are automatically detected
    and resumed from where they left off.
    """

    # Retry configuration for handling transient network failures
    MAX_RETRIES = 3
    INITIAL_BACKOFF = 2.0  # seconds
    BACKOFF_MULTIPLIER = 2.0
    MAX_BACKOFF = 60.0  # seconds

    def load_config(self):
        config_dict = utils.get_config_from_env(types.KaggleModelInitializer)
        self.config = types.KaggleModelInitializer(**config_dict)

    def download_model(self):
        storage_uri_parsed = urlparse(self.config.storage_uri)

        # urlparse treats the part after :// as netloc, path comes after
        # For kaggle://models/google/bert/tensorFlow2/answer-equivalence-bem:
        #   netloc='models', path='/google/bert/tensorFlow2/answer-equivalence-bem'
        if storage_uri_parsed.netloc != "models":
            raise ValueError(
                f"Invalid Kaggle model URI: {self.config.storage_uri}. "
                f"Expected format: kaggle://models/<username>/<model>/<framework>/<variation>"
            )

        path = storage_uri_parsed.path.lstrip("/")
        if len(path.split("/")) < 4:
            raise ValueError(
                f"Invalid Kaggle model URI: {self.config.storage_uri}. "
                f"Expected format: kaggle://models/<username>/<model>/<framework>/<variation>"
            )

        model_handle = path

        logging.info(f"Downloading Kaggle model: {model_handle}")
        logging.info("-" * 40)

        if self.config.access_token:
            # kagglehub 1.x reads KAGGLE_API_TOKEN for authentication.
            # Legacy KAGGLE_USERNAME/KAGGLE_KEY pair is intentionally unsupported
            # as kagglehub 1.x primarily uses KAGGLE_API_TOKEN.
            os.environ["KAGGLE_API_TOKEN"] = self.config.access_token

        os.makedirs(utils.MODEL_PATH, exist_ok=True)

        # Download to cache (supports resume), then copy to output directory
        cache_path = self._download_with_retry(model_handle)
        self._copy_to_output(cache_path, utils.MODEL_PATH)
        logging.info("Model has been downloaded")

    def _download_with_retry(self, model_handle: str):
        """Download model with automatic retry and resume support.

        Downloads to kagglehub's cache directory (default ~/.cache/kagglehub/)
        which automatically supports resume via HTTP Range requests. Partial
        downloads are preserved across pod restarts when cache is on PVC.

        Args:
            model_handle: Kaggle model handle in format owner/model/framework/variation

        Returns:
            str: Path to downloaded model in cache directory
        """
        last_exception = None
        backoff = self.INITIAL_BACKOFF

        for attempt in range(1, self.MAX_RETRIES + 1):
            try:
                logging.info(f"Download attempt {attempt}/{self.MAX_RETRIES}")
                # Download to cache directory (no output_dir parameter)
                # This enables automatic resume support
                cache_path = kagglehub.model_download(handle=model_handle)
                logging.info(f"Downloaded to cache: {cache_path}")
                return cache_path  # Success

            except (
                requests.exceptions.ConnectionError,
                requests.exceptions.Timeout,
                requests.exceptions.ChunkedEncodingError,
            ) as e:
                last_exception = e
                if attempt < self.MAX_RETRIES:
                    logging.warning(
                        f"Download interrupted (attempt {attempt}/{self.MAX_RETRIES}): {e}. "
                        f"Retrying in {backoff:.1f}s... "
                        f"(Partial downloads will be automatically resumed)"
                    )
                    time.sleep(backoff)
                    backoff = min(backoff * self.BACKOFF_MULTIPLIER, self.MAX_BACKOFF)
                else:
                    logging.error(
                        f"Download failed after {self.MAX_RETRIES} attempts: {e}"
                    )

            except Exception as e:
                # Non-retryable errors (auth, validation, etc.)
                logging.error(f"Model download failed: {e}")
                raise

        # All retries exhausted
        raise last_exception

    def _copy_to_output(self, cache_path: str, output_path: str):
        """Copy downloaded model from cache to output directory.

        Uses hardlinks when possible to save disk space, falls back to copy.

        Args:
            cache_path: Source path in kagglehub cache
            output_path: Destination path (/mnt/models)
        """
        import shutil

        logging.info(f"Copying model from {cache_path} to {output_path}")

        # Remove existing files in output directory
        if os.path.exists(output_path) and os.listdir(output_path):
            logging.warning(f"Output directory not empty, cleaning: {output_path}")
            for item in os.listdir(output_path):
                item_path = os.path.join(output_path, item)
                if os.path.isdir(item_path):
                    shutil.rmtree(item_path)
                else:
                    os.remove(item_path)

        # Copy all files from cache to output
        for item in os.listdir(cache_path):
            src = os.path.join(cache_path, item)
            dst = os.path.join(output_path, item)

            if os.path.isdir(src):
                shutil.copytree(src, dst, dirs_exist_ok=True)
            else:
                # Try hardlink first (saves space), fallback to copy
                try:
                    os.link(src, dst)
                    logging.debug(f"Hardlinked: {item}")
                except OSError:
                    shutil.copy2(src, dst)
                    logging.debug(f"Copied: {item}")

        logging.info(f"Model files copied to {output_path}")
