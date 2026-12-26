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
from dataclasses import dataclass
from pathlib import Path
from unittest.mock import MagicMock, Mock

import pytest


@dataclass
class TestCase:
    __test__ = False
    name: str
    answer_start: int
    answer_text: str
    expected_positions: tuple[int, int]


@pytest.fixture
def preprocess_function():
    notebook = json.loads(
        Path(__file__)
        .with_name("fine-tune-distilbert.ipynb")
        .read_text(encoding="utf-8")
    )
    source = next(
        "".join(cell["source"])
        for cell in notebook["cells"]
        if cell["cell_type"] == "code"
        and "def train_distilbert(" in "".join(cell["source"])
    )
    function = next(
        node
        for node in ast.walk(ast.parse(source))
        if isinstance(node, ast.FunctionDef) and node.name == "preprocess_function"
    )
    # Execute the notebook's preprocessing function without downloading a model.
    # Context tokens cover [5, 10) and [11, 15); the other tokens are question,
    # separator, and padding tokens, matching a fast tokenizer's encoding.
    encoded = MagicMock()
    encoded.pop.return_value = [[(0, 0), (0, 1), (0, 0), (5, 10), (11, 15), (0, 0)]]
    encoded.sequence_ids.return_value = [None, 0, None, 1, 1, None]
    values = {}
    encoded.__setitem__.side_effect = values.__setitem__
    encoded.__getitem__.side_effect = values.__getitem__
    namespace = {"tokenizer": Mock(return_value=encoded)}
    module = ast.Module(body=[function], type_ignores=[])
    exec(compile(module, "<notebook-preprocessing>", "exec"), namespace)
    return namespace["preprocess_function"]


@pytest.mark.parametrize(
    "test_case",
    [
        TestCase("fully contained", 6, "abc", (3, 3)),
        TestCase("exact context boundaries", 5, "abcdefghij", (3, 4)),
        TestCase("truncated start", 2, "abcdef", (0, 0)),
        TestCase("truncated end", 12, "abcdef", (0, 0)),
        TestCase("entirely before context", 0, "ab", (0, 0)),
        TestCase("entirely after context", 20, "ab", (0, 0)),
    ],
    ids=lambda test_case: test_case.name,
)
def test_preprocess_function(preprocess_function, test_case):
    result = preprocess_function(
        {
            "question": ["What is the answer?"],
            "context": ["abcdefghijklmnopqrstuvwxyz"],
            "answers": [
                {
                    "answer_start": [test_case.answer_start],
                    "text": [test_case.answer_text],
                }
            ],
        }
    )
    assert (result["start_positions"][0], result["end_positions"][0]) == (
        test_case.expected_positions
    )
