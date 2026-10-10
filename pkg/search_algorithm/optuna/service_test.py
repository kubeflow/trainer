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

from unittest.mock import MagicMock

import grpc
import pytest

from pkg.search_algorithm.optuna.proto import api_pb2
from pkg.search_algorithm.optuna.service import OptunaService


class Aborted(Exception):
    pass


def make_request(
    algorithm="random",
    seed="42",
    trials=(),
    count=3,
    lr_distribution=api_pb2.LOG_UNIFORM,
    lr=("0.0001", "0.1"),
    batch_size=("16", "128"),
):
    parameters = [
        api_pb2.ParameterSpec(
            name="lr",
            parameter_type=api_pb2.DOUBLE,
            feasible_space=api_pb2.FeasibleSpace(
                min=lr[0], max=lr[1], distribution=lr_distribution
            ),
        ),
        api_pb2.ParameterSpec(
            name="batch_size",
            parameter_type=api_pb2.INT,
            feasible_space=api_pb2.FeasibleSpace(
                min=batch_size[0], max=batch_size[1], distribution=api_pb2.UNIFORM
            ),
        ),
        api_pb2.ParameterSpec(
            name="optimizer",
            parameter_type=api_pb2.CATEGORICAL,
            feasible_space=api_pb2.FeasibleSpace(list=["adam", "sgd"]),
        ),
    ]
    settings = []
    if seed is not None:
        settings.append(api_pb2.AlgorithmSetting(name="random_state", value=seed))

    request = api_pb2.GetSuggestionsRequest(
        experiment=api_pb2.Experiment(
            spec=api_pb2.ExperimentSpec(
                algorithm=api_pb2.AlgorithmSpec(
                    algorithm_name=algorithm, algorithm_settings=settings
                ),
                parameter_specs=api_pb2.ExperimentSpec.ParameterSpecs(
                    parameters=parameters
                ),
            )
        ),
        current_request_number=count,
        total_request_number=len(trials),
    )
    for assignments in trials:
        trial = request.trials.add()
        for name, value in assignments.items():
            trial.spec.parameter_assignments.assignments.add(name=name, value=value)
    return request


def get_suggestions(request):
    reply = OptunaService().GetSuggestions(request, MagicMock())
    return [
        {a.name: a.value for a in pa.assignments} for pa in reply.parameter_assignments
    ]


def test_suggestions_in_search_space():
    suggestions = get_suggestions(make_request(count=20))

    assert len(suggestions) == 20
    for s in suggestions:
        assert 0.0001 <= float(s["lr"]) <= 0.1
        assert 16 <= int(s["batch_size"]) <= 128
        assert s["optimizer"] in ("adam", "sgd")


def test_restart_continues_the_sequence():
    # Every call uses a new service, so this is also what a restarted pod does.
    # Which trials share a request depends on when earlier trials finish.
    expected = get_suggestions(make_request(count=6))
    trials = []
    for count in (1, 3, 2):
        trials += get_suggestions(make_request(trials=trials, count=count))

    assert trials == expected
    assert len({t["lr"] for t in trials}) == 6


@pytest.mark.parametrize("missing", [0, 1, 2])
def test_missing_trial_is_suggested_again(missing):
    # A trial can be missing because its creation failed or because it was deleted.
    expected = get_suggestions(make_request(count=4))
    trials = expected[:3]
    lost = trials.pop(missing)

    suggestions = get_suggestions(make_request(trials=trials, count=2))

    assert suggestions == [lost, expected[3]]


def test_repeated_values_are_not_skipped():
    # A small categorical space repeats values, and each repeat is its own trial.
    def request(trials, count):
        r = make_request(trials=trials, count=count)
        del r.experiment.spec.parameter_specs.parameters[:2]
        return r

    expected = get_suggestions(request([], 8))
    trials = get_suggestions(request([], 5))
    trials += get_suggestions(request(trials, 3))

    assert trials == expected


def test_adjacent_seeds_do_not_share_suggestions():
    # With seed + index, trial 1 of seed 42 would be trial 0 of seed 43.
    first = get_suggestions(make_request(seed="42", count=2))
    second = get_suggestions(make_request(seed="43", count=1))

    assert first[1] != second[0]


def test_max_seed():
    # The largest seed the OptimizationJob API accepts.
    suggestions = get_suggestions(make_request(seed="4294967295"))

    assert len(suggestions) == 3


def test_int_bounds_in_decimal_notation():
    # The OptimizationJob API accepts these forms for Int parameters.
    expected = get_suggestions(make_request(batch_size=("10", "100")))

    assert get_suggestions(make_request(batch_size=("10.0", "1e2"))) == expected


def test_log_uniform_samples_on_log_scale():
    suggestions = get_suggestions(make_request(count=200))
    lrs = sorted(float(s["lr"]) for s in suggestions)

    # The median of a log-uniform sample over [1e-4, 1e-1] is near 3e-3,
    # while a uniform sample would put it near 5e-2.
    assert lrs[len(lrs) // 2] < 0.01


def test_no_seed():
    first = get_suggestions(make_request(seed=None))
    second = get_suggestions(make_request(seed=None))

    assert len(first) == len(second) == 3
    assert first != second


@pytest.mark.parametrize(
    "test_case",
    [
        pytest.param(
            {
                "request": make_request(algorithm="tpe"),
                "match": "unsupported algorithm",
            },
            id="unsupported-algorithm",
        ),
        pytest.param(
            {
                "request": make_request(lr_distribution=api_pb2.NORMAL),
                "match": "unsupported distribution NORMAL",
            },
            id="unsupported-distribution",
        ),
        pytest.param(
            {
                "request": make_request(batch_size=("0.5", "4")),
                "match": "parameter 'batch_size': '0.5' is not an integer",
            },
            id="fractional-int-bound",
        ),
        pytest.param(
            {
                "request": make_request(batch_size=("1", "1e100")),
                "match": "parameter 'batch_size': '1e100' is out of range",
            },
            id="int-bound-out-of-range",
        ),
        pytest.param(
            {
                "request": make_request(lr=("-1e308", "1.7e308")),
                "match": "parameter 'lr': range is too large",
            },
            id="float-range-too-large",
        ),
    ],
)
def test_invalid_request(test_case):
    context = MagicMock()
    context.abort.side_effect = Aborted

    with pytest.raises(Aborted):
        OptunaService().GetSuggestions(test_case["request"], context)

    code, message = context.abort.call_args.args
    assert code == grpc.StatusCode.INVALID_ARGUMENT
    assert test_case["match"] in message
