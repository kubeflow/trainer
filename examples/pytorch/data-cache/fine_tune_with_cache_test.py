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

import ast
import json
import os
from dataclasses import dataclass
from pathlib import Path
from types import SimpleNamespace

import pyarrow as pa
import pytest
import torch
from torch.utils.data import IterableDataset


@dataclass
class BatchTestCase:
    reviews: int
    batch_sizes: tuple[int, ...]


@pytest.fixture
def tokenizer():
    def encode(texts, *, max_length, **kwargs):
        row_ids = torch.tensor([int(text) for text in texts])
        tokens = row_ids[:, None].expand(-1, max_length)
        return {"input_ids": tokens, "attention_mask": torch.ones_like(tokens)}

    return encode


@pytest.fixture
def dataset(tokenizer):
    """Load only the notebook's dataset classes without starting training."""
    path = Path(__file__).with_name("fine-tune-with-cache.ipynb")
    cells = json.loads(path.read_text(encoding="utf-8"))["cells"]
    sources = ("".join(cell["source"]) for cell in cells if cell["cell_type"] == "code")
    source = next(code for code in sources if "def train_func(" in code)
    classes = [
        node
        for node in ast.walk(ast.parse(source))
        if isinstance(node, ast.ClassDef)
        and node.name in {"DataCacheDataset", "AmazonReviewDataset"}
    ]
    namespace = {"IterableDataset": IterableDataset, "os": os, "pa": pa, "torch": torch}
    module = ast.Module(body=classes, type_ignores=[])
    exec(compile(module, str(path), "exec"), namespace)
    return namespace["AmazonReviewDataset"](tokenizer)


@pytest.mark.parametrize(
    "case",
    [BatchTestCase(1, (1,)), BatchTestCase(128, (128,)), BatchTestCase(129, (128, 1))],
    ids=lambda case: str(case.reviews),
)
def test_review_batches(dataset, case):
    rows = list(range(case.reviews))
    records = pa.record_batch({"content": [str(i) for i in rows], "label": rows})
    stream = [SimpleNamespace(data=records)]
    batches = dataset.stream_recordbatch_chunks(stream, dataset.batch_size)

    offset = 0
    for batch, size in zip(batches, case.batch_sizes, strict=True):
        assert {key: tuple(value.shape) for key, value in batch.items()} == {
            "input_ids": (size, 128),
            "attention_mask": (size, 128),
            "labels": (size,),
        }
        expected = rows[offset : offset + size]
        assert batch["input_ids"][:, 0].tolist() == expected
        assert batch["labels"].tolist() == expected
        offset += size
    assert dataset.row_count == offset == case.reviews
