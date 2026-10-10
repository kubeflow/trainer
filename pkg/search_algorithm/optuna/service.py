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

import hashlib
import itertools
import math
from collections import Counter

import grpc
import optuna

from pkg.search_algorithm.optuna.proto import api_pb2, api_pb2_grpc

SUPPORTED_ALGORITHM = "random"
SEED_SETTING = "random_state"
# Optuna samples integers as floats, which are exact only up to this value.
MAX_INT = 2**53

optuna.logging.set_verbosity(optuna.logging.WARNING)


def parse_int(value):
    # The OptimizationJob API also accepts integers written as "16.0" or "1e2".
    number = float(value)
    if abs(number) > MAX_INT:
        raise ValueError(f"{value!r} is out of range")
    if not number.is_integer():
        raise ValueError(f"{value!r} is not an integer")
    return int(number)


def build_distribution(parameter):
    space = parameter.feasible_space
    if parameter.parameter_type == api_pb2.CATEGORICAL:
        return optuna.distributions.CategoricalDistribution(list(space.list))

    if space.distribution not in (
        api_pb2.DISTRIBUTION_UNSPECIFIED,
        api_pb2.UNIFORM,
        api_pb2.LOG_UNIFORM,
    ):
        name = api_pb2.Distribution.Name(space.distribution)
        raise ValueError(f"unsupported distribution {name}")
    log = space.distribution == api_pb2.LOG_UNIFORM

    if parameter.parameter_type == api_pb2.DOUBLE:
        low, high = float(space.min), float(space.max)
        if not math.isfinite(high - low):
            raise ValueError("range is too large")
        return optuna.distributions.FloatDistribution(low, high, log=log)
    if parameter.parameter_type == api_pb2.INT:
        return optuna.distributions.IntDistribution(
            parse_int(space.min), parse_int(space.max), log=log
        )
    name = api_pb2.ParameterType.Name(parameter.parameter_type)
    raise ValueError(f"unsupported type {name}")


def build_search_space(parameters):
    space = {}
    for p in parameters:
        try:
            space[p.name] = build_distribution(p)
        except ValueError as e:
            raise ValueError(f"parameter {p.name!r}: {e}") from e
    return space


def parse_seed(settings):
    for s in settings:
        if s.name == SEED_SETTING:
            return int(s.value)
    return None


def trial_seed(seed, index):
    # Hashing keeps the result in the range the sampler accepts, and stops nearby
    # seeds from sharing trials, which seed + index would do.
    digest = hashlib.sha256(f"{seed}/{index}".encode()).digest()
    return int.from_bytes(digest[:4], "big")


def sample(space, seed):
    """Yield suggestions. With a seed, the sequence is always the same."""
    for index in itertools.count():
        sampler = optuna.samplers.RandomSampler(
            seed=None if seed is None else trial_seed(seed, index)
        )
        trial = optuna.create_study(sampler=sampler).ask(fixed_distributions=space)
        yield {name: str(value) for name, value in trial.params.items()}


def get_suggestions(request):
    spec = request.experiment.spec
    if spec.algorithm.algorithm_name != SUPPORTED_ALGORITHM:
        raise ValueError(f"unsupported algorithm {spec.algorithm.algorithm_name!r}")
    space = build_search_space(spec.parameter_specs.parameters)
    seed = parse_seed(spec.algorithm.algorithm_settings)

    # Nothing is kept between calls. With a seed, replay the sequence and skip the
    # trials that already exist, so a restarted service continues where the previous
    # one stopped, and a trial that failed to be created is suggested again.
    # TODO: use the trial index from the request once the API has one (#3950).
    existing = Counter()
    if seed is not None:
        existing.update(
            frozenset(
                (a.name, a.value) for a in t.spec.parameter_assignments.assignments
            )
            for t in request.trials
        )

    suggestions = []
    samples = sample(space, seed)
    while len(suggestions) < request.current_request_number:
        suggestion = next(samples)
        key = frozenset(suggestion.items())
        if existing[key] > 0:
            existing[key] -= 1
        else:
            suggestions.append(suggestion)
    return suggestions


class OptunaService(api_pb2_grpc.SuggestionServicer):
    def GetSuggestions(self, request, context):
        try:
            suggestions = get_suggestions(request)
        except ValueError as e:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, str(e))

        reply = api_pb2.GetSuggestionsReply()
        for suggestion in suggestions:
            reply.parameter_assignments.add(
                assignments=[
                    api_pb2.ParameterAssignment(name=name, value=value)
                    for name, value in suggestion.items()
                ]
            )
        return reply
