/*
Copyright The Kubeflow Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package optimizationjob

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	katibapi "github.com/kubeflow/katib/pkg/apis/manager/v1beta1"
	utilrand "k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/apimachinery/pkg/util/validation"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/util/trainjob"
)

// GetAlgorithmServiceName returns the name of the search algorithm Deployment and Service.
// The name must fit in a 63-character DNS-1035 label. Longer names are truncated and suffixed
// with the first 8 hex characters of the SHA-256 of the full name, so OptimizationJobs whose
// names share a long prefix are very unlikely to share an algorithm service.
func GetAlgorithmServiceName(optJob *trainer.OptimizationJob) string {
	const suffix = "-search-algorithm"
	maxPrefix := 63 - len(suffix)
	prefix := optJob.Name
	if len(prefix) > maxPrefix {
		hash := sha256.Sum256([]byte(optJob.Name))
		shortHash := hex.EncodeToString(hash[:4])
		prefix = strings.TrimRight(prefix[:maxPrefix-len(shortHash)-1], "-") + "-" + shortHash
	}
	return fmt.Sprintf("%s%s", prefix, suffix)
}

// ParameterEnvName returns the trainer environment variable that carries the value of a
// hyperparameter. The parameter name is uppercased to follow environment variable conventions.
func ParameterEnvName(paramName string) string {
	return constants.EnvVarPrefix + strings.ToUpper(paramName)
}

// parameterValues returns the hyperparameter values injected into a trial TrainJob, keyed by
// the parameter names from the OptimizationJob spec.
func parameterValues(optJob *trainer.OptimizationJob, tj *trainer.TrainJob) map[string]string {
	values := make(map[string]string)
	if tj.Spec.Trainer == nil {
		return values
	}
	envValues := make(map[string]string, len(tj.Spec.Trainer.Env))
	for _, env := range tj.Spec.Trainer.Env {
		envValues[env.Name] = env.Value
	}
	for _, param := range optJob.Spec.Parameters {
		// Trials created by earlier releases keep the original case in the env var name.
		value, ok := envValues[constants.EnvVarPrefix+param.Name]
		if !ok {
			value, ok = envValues[ParameterEnvName(param.Name)]
		}
		if ok {
			values[param.Name] = value
		}
	}
	return values
}

func getAlgorithmName(optJob *trainer.OptimizationJob) string {
	if optJob.Spec.SearchAlgorithm != nil {
		if optJob.Spec.SearchAlgorithm.Random != nil {
			return "random"
		}
	}
	return ""
}

const (
	// trialNameSeparator separates the OptimizationJob name prefix from the random suffix in generated trial TrainJob names.
	trialNameSeparator = "-"
	// trialRandomSuffixLength is the length of the random suffix appended to trial TrainJob names.
	trialRandomSuffixLength = 5
	// trialSuffixLength is the total overhead added to the OptimizationJob name prefix.
	trialSuffixLength = len(trialNameSeparator) + trialRandomSuffixLength // 6
)

// GenerateTrialName gives each trial a random suffix, including trials with
// identical parameter assignments.
func GenerateTrialName(optJobName string) string {
	return generateTrialName(optJobName, utilrand.String(trialRandomSuffixLength))
}

func generateTrialName(optJobName, randomSuffix string) string {
	maxPrefix := validation.DNS1035LabelMaxLength - trialSuffixLength
	prefix := optJobName
	if len(prefix) > maxPrefix {
		prefix = strings.TrimRight(prefix[:maxPrefix], "-")
	}
	return prefix + trialNameSeparator + randomSuffix
}

// MaxOptimizationJobNameLength returns the maximum allowed length of an OptimizationJob name
// for a given maximum TrainJob name length.
func MaxOptimizationJobNameLength(maxTrainJobLength int) int {
	maxLen := maxTrainJobLength - trialSuffixLength
	if maxLen < 0 {
		return 0
	}
	return maxLen
}

var ErrObjectiveMetricMissing = errors.New("objective metric is missing")

// GetFinalObjectiveMetric returns the last reported objective metric and its finite numeric value.
func GetFinalObjectiveMetric(tj *trainer.TrainJob, metricName string) (*trainer.Metric, float64, error) {
	if tj.Status.TrainerStatus == nil {
		return nil, 0, fmt.Errorf("%w: %q", ErrObjectiveMetricMissing, metricName)
	}

	for i := len(tj.Status.TrainerStatus.Metrics) - 1; i >= 0; i-- {
		metric := &tj.Status.TrainerStatus.Metrics[i]
		if metric.Name != metricName {
			continue
		}
		value, err := strconv.ParseFloat(metric.Value, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, 0, fmt.Errorf("objective metric %q has invalid value %q", metricName, metric.Value)
		}
		return metric, value, nil
	}

	return nil, 0, fmt.Errorf("%w: %q", ErrObjectiveMetricMissing, metricName)
}

func ExtractBestResult(optJob *trainer.OptimizationJob, trainJobs []trainer.TrainJob) *trainer.Result {
	if len(optJob.Spec.Objectives) == 0 || optJob.Spec.Objectives[0].Metric == "" {
		return nil
	}

	targetMetric := optJob.Spec.Objectives[0].Metric

	var bestJob *trainer.TrainJob
	var bestVal float64

	for i, tj := range trainJobs {
		_, val, err := GetFinalObjectiveMetric(&tj, targetMetric)
		if err != nil {
			continue
		}

		if bestJob == nil {
			bestJob = &trainJobs[i]
			bestVal = val
		} else if val == bestVal {
			// Break ties by creation time, then by name, so the result does not
			// depend on the order of trainJobs.
			if trainJobs[i].CreationTimestamp.Before(&bestJob.CreationTimestamp) {
				bestJob = &trainJobs[i]
			} else if trainJobs[i].CreationTimestamp.Equal(&bestJob.CreationTimestamp) {
				if trainJobs[i].Name < bestJob.Name {
					bestJob = &trainJobs[i]
				}
			}
		} else if optJob.Spec.Objectives[0].Direction == trainer.ObjectiveDirectionMaximize && val > bestVal {
			bestJob = &trainJobs[i]
			bestVal = val
		} else if optJob.Spec.Objectives[0].Direction == trainer.ObjectiveDirectionMinimize && val < bestVal {
			bestJob = &trainJobs[i]
			bestVal = val
		}
	}

	if bestJob == nil {
		return nil
	}

	res := &trainer.Result{
		TrainJobName: bestJob.Name,
	}

	// Sort parameters alphabetically to avoid non-deterministic status updates
	paramMap := parameterValues(optJob, bestJob)
	paramNames := slices.Collect(maps.Keys(paramMap))

	sort.Strings(paramNames)
	for _, name := range paramNames {
		res.Parameters = append(res.Parameters, trainer.ParameterAssignment{
			Name:  name,
			Value: paramMap[name],
		})
	}

	return res
}

func BuildSuggestionRequest(optJob *trainer.OptimizationJob, trainJobs []trainer.TrainJob, trialsToSpawn int32) (*katibapi.GetSuggestionsRequest, error) {
	algorithmName := getAlgorithmName(optJob)
	if algorithmName == "" {
		return nil, fmt.Errorf("unsupported or missing search algorithm: only 'random' is supported")
	}

	var targetMetric string
	var objectiveType katibapi.ObjectiveType
	if len(optJob.Spec.Objectives) > 0 && optJob.Spec.Objectives[0].Metric != "" {
		targetMetric = optJob.Spec.Objectives[0].Metric
		if optJob.Spec.Objectives[0].Direction == trainer.ObjectiveDirectionMaximize {
			objectiveType = katibapi.ObjectiveType_MAXIMIZE
		} else {
			objectiveType = katibapi.ObjectiveType_MINIMIZE
		}
	}

	var grpcParams []*katibapi.ParameterSpec
	for _, p := range optJob.Spec.Parameters {
		paramType := katibapi.ParameterType_DOUBLE
		var feasibleSpace *katibapi.FeasibleSpace

		if p.SearchSpace.Uniform.Min != "" && p.SearchSpace.Uniform.Max != "" {
			if p.SearchSpace.Uniform.Type == trainer.ParameterTypeInt {
				paramType = katibapi.ParameterType_INT
			}
			feasibleSpace = &katibapi.FeasibleSpace{
				Min:          string(p.SearchSpace.Uniform.Min),
				Max:          string(p.SearchSpace.Uniform.Max),
				Distribution: katibapi.Distribution_UNIFORM,
			}
		} else if p.SearchSpace.LogUniform.Min != "" && p.SearchSpace.LogUniform.Max != "" {
			if p.SearchSpace.LogUniform.Type == trainer.ParameterTypeInt {
				paramType = katibapi.ParameterType_INT
			}
			feasibleSpace = &katibapi.FeasibleSpace{
				Min:          string(p.SearchSpace.LogUniform.Min),
				Max:          string(p.SearchSpace.LogUniform.Max),
				Distribution: katibapi.Distribution_LOG_UNIFORM,
			}
		} else if len(p.SearchSpace.Categorical.Choices) > 0 {
			paramType = katibapi.ParameterType_CATEGORICAL
			feasibleSpace = &katibapi.FeasibleSpace{
				List: p.SearchSpace.Categorical.Choices,
			}
		}

		grpcParams = append(grpcParams, &katibapi.ParameterSpec{
			Name:          p.Name,
			ParameterType: paramType,
			FeasibleSpace: feasibleSpace,
		})
	}

	req := &katibapi.GetSuggestionsRequest{
		Experiment: &katibapi.Experiment{
			Name: optJob.Name,
			Spec: &katibapi.ExperimentSpec{
				Algorithm: &katibapi.AlgorithmSpec{
					AlgorithmName: algorithmName,
				},
				Objective: &katibapi.ObjectiveSpec{
					Type:                objectiveType,
					ObjectiveMetricName: targetMetric,
				},
				ParameterSpecs: &katibapi.ExperimentSpec_ParameterSpecs{
					Parameters: grpcParams,
				},
			},
		},
		CurrentRequestNumber: trialsToSpawn,
		TotalRequestNumber:   int32(len(trainJobs)),
	}
	if optJob.Spec.SearchAlgorithm != nil &&
		optJob.Spec.SearchAlgorithm.Random != nil &&
		optJob.Spec.SearchAlgorithm.Random.Seed != nil {
		req.Experiment.Spec.Algorithm.AlgorithmSettings = []*katibapi.AlgorithmSetting{
			{
				Name:  "random_state",
				Value: strconv.FormatInt(*optJob.Spec.SearchAlgorithm.Random.Seed, 10),
			},
		}
	}

	for _, tj := range trainJobs {
		trial := &katibapi.Trial{
			Name: tj.Name,
			Spec: &katibapi.TrialSpec{
				Objective: &katibapi.ObjectiveSpec{
					ObjectiveMetricName: targetMetric,
				},
				ParameterAssignments: &katibapi.TrialSpec_ParameterAssignments{
					Assignments: []*katibapi.ParameterAssignment{},
				},
			},
		}

		// Reconstruct ParameterAssignments from TrainJob EnvVars
		values := parameterValues(optJob, &tj)
		for _, param := range optJob.Spec.Parameters {
			if value, ok := values[param.Name]; ok {
				trial.Spec.ParameterAssignments.Assignments = append(
					trial.Spec.ParameterAssignments.Assignments,
					&katibapi.ParameterAssignment{
						Name:  param.Name,
						Value: value,
					},
				)
			}
		}

		// Reconstruct Trial metrics or pass in-flight state
		if trainjob.IsTrainJobFinished(&tj) {
			metric, _, err := GetFinalObjectiveMetric(&tj, targetMetric)
			if err != nil {
				return nil, fmt.Errorf("completed trial %q: %w", tj.Name, err)
			}
			trial.Status = &katibapi.TrialStatus{
				Condition: katibapi.TrialStatus_SUCCEEDED,
				Observation: &katibapi.Observation{
					Metrics: []*katibapi.Metric{
						{Name: metric.Name, Value: metric.Value},
					},
				},
			}
		} else {
			// Inform Optuna that this trial is running to avoid duplicate parameters
			trial.Status = &katibapi.TrialStatus{
				Condition: katibapi.TrialStatus_RUNNING,
			}
		}
		req.Trials = append(req.Trials, trial)
	}

	return req, nil
}
