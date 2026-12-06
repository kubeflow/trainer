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
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	katibapi "github.com/kubeflow/katib/pkg/apis/manager/v1beta1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
)

func TestGetAlgorithmServiceName(t *testing.T) {
	cases := map[string]struct {
		jobName string
		want    string
	}{
		"standard short name": {
			jobName: "my-optjob",
			want:    "my-optjob-search-algorithm",
		},
		"name at max limit without truncation": {
			jobName: strings.Repeat("a", 46),
			want:    strings.Repeat("a", 46) + "-search-algorithm",
		},
		"shortest name that gets a hash": {
			jobName: strings.Repeat("a", 47),
			want:    strings.Repeat("a", 37) + "-11eaed93-search-algorithm",
		},
		"63-character name gets a hash": {
			jobName: strings.Repeat("a", 63),
			want:    strings.Repeat("a", 37) + "-7d3e74a0-search-algorithm",
		},
		"long name gets truncated to 63 chars with a hash of the full name": {
			jobName: strings.Repeat("a", 60),
			want:    strings.Repeat("a", 37) + "-11ee3912-search-algorithm",
		},
		"long name with hyphen at truncation boundary gets trimmed": {
			// 36 'a's + '-' + 23 'b's = 60 chars.
			// Truncating to 37 gives 36 'a's + '-'. TrimRight removes the hyphen.
			jobName: strings.Repeat("a", 36) + "-" + strings.Repeat("b", 23),
			want:    strings.Repeat("a", 36) + "-604b735b-search-algorithm",
		},
		"name sharing a 46-character prefix, run-a": {
			jobName: strings.Repeat("b", 46) + "-run-a",
			want:    strings.Repeat("b", 37) + "-480294b5-search-algorithm",
		},
		"name sharing a 46-character prefix, run-b": {
			jobName: strings.Repeat("b", 46) + "-run-b",
			want:    strings.Repeat("b", 37) + "-6a6e29cc-search-algorithm",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			job := &trainer.OptimizationJob{
				ObjectMeta: metav1.ObjectMeta{Name: tc.jobName},
			}
			got := GetAlgorithmServiceName(job)
			if got != tc.want {
				t.Errorf("GetAlgorithmServiceName() = %q, want %q", got, tc.want)
			}
			if len(got) > 63 {
				t.Errorf("GetAlgorithmServiceName() length %d exceeds 63 characters: %q", len(got), got)
			}
			if errs := validation.IsDNS1035Label(got); len(errs) > 0 {
				t.Errorf("GetAlgorithmServiceName() = %q is not a valid DNS-1035 label: %v", got, errs)
			}
		})
	}
}

func TestGetAlgorithmName(t *testing.T) {
	cases := map[string]struct {
		optJob *trainer.OptimizationJob
		want   string
	}{
		"nil SearchAlgorithm returns empty": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{},
			},
			want: "",
		},
		"nil Random in SearchAlgorithm returns empty": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					SearchAlgorithm: &trainer.SearchAlgorithm{},
				},
			},
			want: "",
		},
		"random search algorithm returns random": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					SearchAlgorithm: &trainer.SearchAlgorithm{
						Random: &trainer.RandomAlgorithm{},
					},
				},
			},
			want: "random",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := getAlgorithmName(tc.optJob)
			if got != tc.want {
				t.Errorf("getAlgorithmName() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGenerateTrialName(t *testing.T) {
	t.Run("random suffixes distinguish trials", func(t *testing.T) {
		name1 := generateTrialName("my-optjob", "12345")
		name2 := generateTrialName("my-optjob", "67890")
		if name1 == name2 {
			t.Fatalf("trial names must differ for different suffixes: %q", name1)
		}
		if name1 != "my-optjob-12345" {
			t.Errorf("unexpected trial name %q", name1)
		}
	})

	t.Run("generated suffix has expected format", func(t *testing.T) {
		name := GenerateTrialName("my-optjob")
		if !strings.HasPrefix(name, "my-optjob-") || len(name) != len("my-optjob-")+5 {
			t.Errorf("unexpected generated trial name %q", name)
		}
	})

	t.Run("length limit of 63 characters is enforced", func(t *testing.T) {
		longName := strings.Repeat("x", 60)
		trialName := generateTrialName(longName, "12345")
		if len(trialName) > 63 {
			t.Errorf("GenerateTrialName length %d exceeds 63 characters: %q", len(trialName), trialName)
		}
		if !strings.HasSuffix(trialName, "-12345") {
			t.Errorf("GenerateTrialName does not end with '-12345': %q", trialName)
		}
	})
}

func TestMaxOptimizationJobNameLength(t *testing.T) {
	cases := map[string]struct {
		maxTrainJobLen int
		wantLen        int
	}{
		"dataset-initializer with max TrainJob length 33": {
			maxTrainJobLen: 33,
			wantLen:        27,
		},
		"node with max TrainJob length 48": {
			maxTrainJobLen: 48,
			wantLen:        42,
		},
		"launcher with max TrainJob length 44": {
			maxTrainJobLen: 44,
			wantLen:        38,
		},
		"trainJob length less than trial suffix length clamps to 0": {
			maxTrainJobLen: 5,
			wantLen:        0,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := MaxOptimizationJobNameLength(tc.maxTrainJobLen)
			if got != tc.wantLen {
				t.Errorf("MaxOptimizationJobNameLength(%d) = %d, want %d", tc.maxTrainJobLen, got, tc.wantLen)
			}
		})
	}
}

func TestParameterEnvName(t *testing.T) {
	cases := map[string]struct {
		paramName string
		want      string
	}{
		"lowercase name is uppercased": {
			paramName: "learning_rate",
			want:      "KUBEFLOW_TRAINER_OPT_LEARNING_RATE",
		},
		"mixed case name is uppercased": {
			paramName: "batchSize",
			want:      "KUBEFLOW_TRAINER_OPT_BATCHSIZE",
		},
		"uppercase name is unchanged": {
			paramName: "LR",
			want:      "KUBEFLOW_TRAINER_OPT_LR",
		},
		"leading underscore and digits are kept": {
			paramName: "_layer2",
			want:      "KUBEFLOW_TRAINER_OPT__LAYER2",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := ParameterEnvName(tc.paramName); got != tc.want {
				t.Errorf("ParameterEnvName(%q) = %q, want %q", tc.paramName, got, tc.want)
			}
		})
	}
}

func TestGetFinalObjectiveMetric(t *testing.T) {
	cases := map[string]struct {
		metrics         []trainer.Metric
		noTrainerStatus bool
		wantValue       float64
		wantMissing     bool
		wantErr         bool
	}{
		"no trainer status":     {noTrainerStatus: true, wantMissing: true, wantErr: true},
		"no metrics":            {wantMissing: true, wantErr: true},
		"unrelated metric":      {metrics: []trainer.Metric{{Name: "loss", Value: "0.1"}}, wantMissing: true, wantErr: true},
		"malformed value":       {metrics: []trainer.Metric{{Name: "accuracy", Value: "n/a"}}, wantErr: true},
		"NaN value":             {metrics: []trainer.Metric{{Name: "accuracy", Value: "NaN"}}, wantErr: true},
		"infinite value":        {metrics: []trainer.Metric{{Name: "accuracy", Value: "+Inf"}}, wantErr: true},
		"last matching value":   {metrics: []trainer.Metric{{Name: "accuracy", Value: "0.5"}, {Name: "loss", Value: "0.2"}, {Name: "accuracy", Value: "0.9"}}, wantValue: 0.9},
		"last matching invalid": {metrics: []trainer.Metric{{Name: "accuracy", Value: "0.5"}, {Name: "accuracy", Value: "NaN"}}, wantErr: true},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			job := &trainer.TrainJob{}
			if !tc.noTrainerStatus {
				job.Status.TrainerStatus = &trainer.TrainerStatus{Metrics: tc.metrics}
			}
			metric, value, err := GetFinalObjectiveMetric(job, "accuracy")
			if (err != nil) != tc.wantErr {
				t.Fatalf("GetFinalObjectiveMetric() error = %v, want error %v", err, tc.wantErr)
			}
			if errors.Is(err, ErrObjectiveMetricMissing) != tc.wantMissing {
				t.Errorf("GetFinalObjectiveMetric() missing error = %v, want %v", err, tc.wantMissing)
			}
			if !tc.wantErr && (metric == nil || metric.Value != "0.9" || value != tc.wantValue) {
				t.Errorf("GetFinalObjectiveMetric() = (%v, %v), want final metric value %v", metric, value, tc.wantValue)
			}
		})
	}
}

func TestExtractBestResult(t *testing.T) {
	cases := map[string]struct {
		optJob    *trainer.OptimizationJob
		trainJobs []trainer.TrainJob
		want      *trainer.Result
	}{
		"no objectives returns nil": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-1"},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "0.9"}},
						},
					},
				},
			},
			want: nil,
		},
		"maximize direction selects highest metric": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					Objectives: []trainer.Objective{
						{Metric: "accuracy", Direction: trainer.ObjectiveDirectionMaximize},
					},
					Parameters: []trainer.Parameter{{Name: "lr"}, {Name: "epochs"}},
				},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-low"},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.001"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "0.75"}},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-high"},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.01"},
								{Name: ParameterEnvName("epochs"), Value: "10"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "0.95"}},
						},
					},
				},
			},
			want: &trainer.Result{
				TrainJobName: "tj-high",
				Parameters: []trainer.ParameterAssignment{
					{Name: "epochs", Value: "10"},
					{Name: "lr", Value: "0.01"},
				},
			},
		},
		"minimize direction selects lowest metric": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					Objectives: []trainer.Objective{
						{Metric: "loss", Direction: trainer.ObjectiveDirectionMinimize},
					},
					Parameters: []trainer.Parameter{{Name: "lr"}, {Name: "epochs"}},
				},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-high-loss"},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.01"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "loss", Value: "1.25"}},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-low-loss"},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.001"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "loss", Value: "0.25"}},
						},
					},
				},
			},
			want: &trainer.Result{
				TrainJobName: "tj-low-loss",
				Parameters: []trainer.ParameterAssignment{
					{Name: "lr", Value: "0.001"},
				},
			},
		},
		"tie on objective value picks the earlier trial": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					Objectives: []trainer.Objective{
						{Metric: "accuracy", Direction: trainer.ObjectiveDirectionMaximize},
					},
					Parameters: []trainer.Parameter{{Name: "lr"}, {Name: "epochs"}},
				},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "tj-later",
						CreationTimestamp: metav1.NewTime(time.Unix(200, 0)),
					},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.01"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "1.0"}},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "tj-earlier",
						CreationTimestamp: metav1.NewTime(time.Unix(100, 0)),
					},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.001"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "1.0"}},
						},
					},
				},
			},
			want: &trainer.Result{
				TrainJobName: "tj-earlier",
				Parameters: []trainer.ParameterAssignment{
					{Name: "lr", Value: "0.001"},
				},
			},
		},
		"tie on objective value and creation time picks the smaller name": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					Objectives: []trainer.Objective{
						{Metric: "accuracy", Direction: trainer.ObjectiveDirectionMaximize},
					},
					Parameters: []trainer.Parameter{{Name: "lr"}, {Name: "epochs"}},
				},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "tj-b",
						CreationTimestamp: metav1.NewTime(time.Unix(100, 0)),
					},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.01"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "1.0"}},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "tj-a",
						CreationTimestamp: metav1.NewTime(time.Unix(100, 0)),
					},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.001"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "1.0"}},
						},
					},
				},
			},
			want: &trainer.Result{
				TrainJobName: "tj-a",
				Parameters: []trainer.ParameterAssignment{
					{Name: "lr", Value: "0.001"},
				},
			},
		},
		"tie with minimize direction picks the earlier trial": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					Objectives: []trainer.Objective{
						{Metric: "loss", Direction: trainer.ObjectiveDirectionMinimize},
					},
					Parameters: []trainer.Parameter{{Name: "lr"}, {Name: "epochs"}},
				},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "tj-later",
						CreationTimestamp: metav1.NewTime(time.Unix(200, 0)),
					},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.01"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "loss", Value: "0.25"}},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "tj-earlier",
						CreationTimestamp: metav1.NewTime(time.Unix(100, 0)),
					},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.001"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "loss", Value: "0.25"}},
						},
					},
				},
			},
			want: &trainer.Result{
				TrainJobName: "tj-earlier",
				Parameters: []trainer.ParameterAssignment{
					{Name: "lr", Value: "0.001"},
				},
			},
		},
		"multiple epochs logs picks final occurrence of metric": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					Objectives: []trainer.Objective{
						{Metric: "accuracy", Direction: trainer.ObjectiveDirectionMaximize},
					},
					Parameters: []trainer.Parameter{{Name: "lr"}, {Name: "epochs"}},
				},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-multi-epoch"},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: ParameterEnvName("lr"), Value: "0.01"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{
								{Name: "accuracy", Value: "0.50"},
								{Name: "accuracy", Value: "0.75"},
								{Name: "accuracy", Value: "0.88"},
							},
						},
					},
				},
			},
			want: &trainer.Result{
				TrainJobName: "tj-multi-epoch",
				Parameters: []trainer.ParameterAssignment{
					{Name: "lr", Value: "0.01"},
				},
			},
		},
		"non-finite or unparseable metric values are ignored": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					Objectives: []trainer.Objective{
						{Metric: "accuracy", Direction: trainer.ObjectiveDirectionMaximize},
					},
					Parameters: []trainer.Parameter{{Name: "lr"}, {Name: "epochs"}},
				},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-invalid"},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "NaN"}},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-infinite"},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "+Inf"}},
						},
					},
				},
			},
			want: nil,
		},
		"result keeps original parameter names and ignores env vars outside the search space": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					Objectives: []trainer.Objective{
						{Metric: "accuracy", Direction: trainer.ObjectiveDirectionMaximize},
					},
					Parameters: []trainer.Parameter{{Name: "learningRate"}, {Name: "batch_size"}},
				},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-1"},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: "KUBEFLOW_TRAINER_OPT_LEARNINGRATE", Value: "0.01"},
								{Name: "KUBEFLOW_TRAINER_OPT_BATCH_SIZE", Value: "32"},
								{Name: "KUBEFLOW_TRAINER_OPT_UNRELATED", Value: "x"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "0.9"}},
						},
					},
				},
			},
			want: &trainer.Result{
				TrainJobName: "tj-1",
				Parameters: []trainer.ParameterAssignment{
					{Name: "batch_size", Value: "32"},
					{Name: "learningRate", Value: "0.01"},
				},
			},
		},
		"result keeps parameters of trials created with the original case env names": {
			optJob: &trainer.OptimizationJob{
				Spec: trainer.OptimizationJobSpec{
					Objectives: []trainer.Objective{
						{Metric: "accuracy", Direction: trainer.ObjectiveDirectionMaximize},
					},
					Parameters: []trainer.Parameter{{Name: "lr"}, {Name: "LR"}},
				},
			},
			trainJobs: []trainer.TrainJob{
				{
					ObjectMeta: metav1.ObjectMeta{Name: "tj-1"},
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: "KUBEFLOW_TRAINER_OPT_lr", Value: "0.01"},
								{Name: "KUBEFLOW_TRAINER_OPT_LR", Value: "0.02"},
							},
						},
					},
					Status: trainer.TrainJobStatus{
						Conditions: []metav1.Condition{
							{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
						},
						TrainerStatus: &trainer.TrainerStatus{
							Metrics: []trainer.Metric{{Name: "accuracy", Value: "0.9"}},
						},
					},
				},
			},
			want: &trainer.Result{
				TrainJobName: "tj-1",
				Parameters: []trainer.ParameterAssignment{
					{Name: "LR", Value: "0.02"},
					{Name: "lr", Value: "0.01"},
				},
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := ExtractBestResult(tc.optJob, tc.trainJobs)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("ExtractBestResult() mismatch (-want +got):\n%s", diff)
			}

			// The result must not depend on the order of trainJobs.
			reversed := slices.Clone(tc.trainJobs)
			slices.Reverse(reversed)
			got = ExtractBestResult(tc.optJob, reversed)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("ExtractBestResult() with reversed trainJobs mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBuildSuggestionRequest(t *testing.T) {
	t.Run("rejects completed trial without a valid objective metric", func(t *testing.T) {
		optJob := &trainer.OptimizationJob{Spec: trainer.OptimizationJobSpec{
			SearchAlgorithm: &trainer.SearchAlgorithm{Random: &trainer.RandomAlgorithm{}},
			Objectives:      []trainer.Objective{{Metric: "accuracy"}},
		}}
		cases := map[string][]trainer.Metric{
			"no metrics": nil,
			"missing":    {{Name: "loss", Value: "0.1"}},
			"malformed":  {{Name: "accuracy", Value: "n/a"}},
			"NaN":        {{Name: "accuracy", Value: "NaN"}},
			"infinite":   {{Name: "accuracy", Value: "+Inf"}},
		}
		for name, metrics := range cases {
			t.Run(name, func(t *testing.T) {
				trial := trainer.TrainJob{
					ObjectMeta: metav1.ObjectMeta{Name: "completed-trial"},
					Status: trainer.TrainJobStatus{
						Conditions:    []metav1.Condition{{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue}},
						TrainerStatus: &trainer.TrainerStatus{Metrics: metrics},
					},
				}
				if req, err := BuildSuggestionRequest(optJob, []trainer.TrainJob{trial}, 1); err == nil || req != nil || !strings.Contains(err.Error(), "completed-trial") {
					t.Errorf("BuildSuggestionRequest() = (%v, %v), want trial-specific error", req, err)
				}
			})
		}
	})

	t.Run("passes random seed to algorithm service", func(t *testing.T) {
		seed := int64(42)
		optJob := &trainer.OptimizationJob{
			ObjectMeta: metav1.ObjectMeta{Name: "seeded-optjob"},
			Spec: trainer.OptimizationJobSpec{
				SearchAlgorithm: &trainer.SearchAlgorithm{
					Random: &trainer.RandomAlgorithm{Seed: &seed},
				},
			},
		}

		req, err := BuildSuggestionRequest(optJob, nil, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		settings := req.Experiment.Spec.Algorithm.AlgorithmSettings
		if len(settings) != 1 {
			t.Fatalf("expected one algorithm setting, got %d", len(settings))
		}
		if settings[0].Name != "random_state" || settings[0].Value != "42" {
			t.Fatalf("unexpected random seed setting: %+v", settings[0])
		}
	})

	t.Run("unsupported or missing algorithm returns error", func(t *testing.T) {
		optJob := &trainer.OptimizationJob{
			ObjectMeta: metav1.ObjectMeta{Name: "optjob-no-algo"},
			Spec:       trainer.OptimizationJobSpec{},
		}
		_, err := BuildSuggestionRequest(optJob, nil, 1)
		if err == nil {
			t.Errorf("expected error for missing search algorithm, got nil")
		}
	})

	t.Run("search space mapping across all parameter types", func(t *testing.T) {
		optJob := &trainer.OptimizationJob{
			ObjectMeta: metav1.ObjectMeta{Name: "optjob-params"},
			Spec: trainer.OptimizationJobSpec{
				SearchAlgorithm: &trainer.SearchAlgorithm{
					Random: &trainer.RandomAlgorithm{},
				},
				Objectives: []trainer.Objective{
					{Metric: "val_loss", Direction: trainer.ObjectiveDirectionMinimize},
				},
				Parameters: []trainer.Parameter{
					{
						Name: "lr",
						SearchSpace: &trainer.SearchSpace{
							Uniform: trainer.UniformSpace{
								Min:  "0.001",
								Max:  "0.1",
								Type: trainer.ParameterTypeFloat,
							},
						},
					},
					{
						Name: "num_layers",
						SearchSpace: &trainer.SearchSpace{
							Uniform: trainer.UniformSpace{
								Min:  "1",
								Max:  "10",
								Type: trainer.ParameterTypeInt,
							},
						},
					},
					{
						Name: "weight_decay",
						SearchSpace: &trainer.SearchSpace{
							LogUniform: trainer.LogUniformSpace{
								Min:  "0.00001",
								Max:  "0.01",
								Type: trainer.ParameterTypeFloat,
							},
						},
					},
					{
						Name: "log_int_param",
						SearchSpace: &trainer.SearchSpace{
							LogUniform: trainer.LogUniformSpace{
								Min:  "1",
								Max:  "100",
								Type: trainer.ParameterTypeInt,
							},
						},
					},
					{
						Name: "optimizer",
						SearchSpace: &trainer.SearchSpace{
							Categorical: trainer.CategoricalSpace{
								Choices: []string{"adam", "sgd", "adamw"},
							},
						},
					},
				},
			},
		}

		req, err := BuildSuggestionRequest(optJob, nil, 2)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if req.CurrentRequestNumber != 2 {
			t.Errorf("expected CurrentRequestNumber=2, got %d", req.CurrentRequestNumber)
		}
		if req.TotalRequestNumber != 0 {
			t.Errorf("expected TotalRequestNumber=0, got %d", req.TotalRequestNumber)
		}
		if req.Experiment.Spec.Algorithm.AlgorithmName != "random" {
			t.Errorf("expected algorithm 'random', got %q", req.Experiment.Spec.Algorithm.AlgorithmName)
		}
		if req.Experiment.Spec.Objective.Type != katibapi.ObjectiveType_MINIMIZE {
			t.Errorf("expected MINIMIZE objective, got %v", req.Experiment.Spec.Objective.Type)
		}
		if req.Experiment.Spec.Objective.ObjectiveMetricName != "val_loss" {
			t.Errorf("expected 'val_loss' metric, got %q", req.Experiment.Spec.Objective.ObjectiveMetricName)
		}

		params := req.Experiment.Spec.ParameterSpecs.Parameters
		if len(params) != 5 {
			t.Fatalf("expected 5 parameters, got %d", len(params))
		}

		// Verify Uniform Float
		if params[0].Name != "lr" || params[0].ParameterType != katibapi.ParameterType_DOUBLE ||
			params[0].FeasibleSpace.Distribution != katibapi.Distribution_UNIFORM {
			t.Errorf("unexpected parameter 0 (lr): %+v", params[0])
		}
		// Verify Uniform Int
		if params[1].Name != "num_layers" || params[1].ParameterType != katibapi.ParameterType_INT ||
			params[1].FeasibleSpace.Distribution != katibapi.Distribution_UNIFORM {
			t.Errorf("unexpected parameter 1 (num_layers): %+v", params[1])
		}
		// Verify LogUniform Float
		if params[2].Name != "weight_decay" || params[2].ParameterType != katibapi.ParameterType_DOUBLE ||
			params[2].FeasibleSpace.Distribution != katibapi.Distribution_LOG_UNIFORM {
			t.Errorf("unexpected parameter 2 (weight_decay): %+v", params[2])
		}
		// Verify LogUniform Int
		if params[3].Name != "log_int_param" || params[3].ParameterType != katibapi.ParameterType_INT ||
			params[3].FeasibleSpace.Distribution != katibapi.Distribution_LOG_UNIFORM {
			t.Errorf("unexpected parameter 3 (log_int_param): %+v", params[3])
		}
		// Verify Categorical
		if params[4].Name != "optimizer" || params[4].ParameterType != katibapi.ParameterType_CATEGORICAL {
			t.Errorf("unexpected parameter 4 (optimizer): %+v", params[4])
		}
		if diff := cmp.Diff([]string{"adam", "sgd", "adamw"}, params[4].FeasibleSpace.List); diff != "" {
			t.Errorf("categorical choices mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("trial history reconstruction for completed and in-flight trials", func(t *testing.T) {
		optJob := &trainer.OptimizationJob{
			ObjectMeta: metav1.ObjectMeta{Name: "optjob-history"},
			Spec: trainer.OptimizationJobSpec{
				SearchAlgorithm: &trainer.SearchAlgorithm{
					Random: &trainer.RandomAlgorithm{},
				},
				Objectives: []trainer.Objective{
					{Metric: "accuracy", Direction: trainer.ObjectiveDirectionMaximize},
				},
				Parameters: []trainer.Parameter{{Name: "learningRate", SearchSpace: &trainer.SearchSpace{Uniform: trainer.UniformSpace{Min: "0.001", Max: "0.1"}}}},
			},
		}

		trainJobs := []trainer.TrainJob{
			{
				ObjectMeta: metav1.ObjectMeta{Name: "trial-completed"},
				Spec: trainer.TrainJobSpec{
					Trainer: &trainer.Trainer{
						Env: []corev1.EnvVar{
							{Name: "KUBEFLOW_TRAINER_OPT_LEARNINGRATE", Value: "0.01"},
							{Name: "OTHER_ENV", Value: "ignore_me"},
						},
					},
				},
				Status: trainer.TrainJobStatus{
					Conditions: []metav1.Condition{
						{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
					},
					TrainerStatus: &trainer.TrainerStatus{
						Metrics: []trainer.Metric{
							{Name: "other_metric", Value: "10"},
							{Name: "accuracy", Value: "0.92"},
						},
					},
				},
			},
			{
				ObjectMeta: metav1.ObjectMeta{Name: "trial-running"},
				Spec: trainer.TrainJobSpec{
					Trainer: &trainer.Trainer{
						Env: []corev1.EnvVar{
							// Created by an earlier release, before env var names were uppercased.
							{Name: "KUBEFLOW_TRAINER_OPT_learningRate", Value: "0.05"},
						},
					},
				},
				Status: trainer.TrainJobStatus{
					// No Complete condition -> in-flight
				},
			},
		}

		req, err := BuildSuggestionRequest(optJob, trainJobs, 1)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if req.TotalRequestNumber != 2 {
			t.Errorf("expected TotalRequestNumber=2, got %d", req.TotalRequestNumber)
		}
		if len(req.Trials) != 2 {
			t.Fatalf("expected 2 trials, got %d", len(req.Trials))
		}

		// Trial 1: Completed
		t1 := req.Trials[0]
		if t1.Name != "trial-completed" {
			t.Errorf("expected trial name 'trial-completed', got %q", t1.Name)
		}
		if t1.Spec.GetObjective().GetObjectiveMetricName() != "accuracy" {
			t.Errorf("expected completed trial objective metric accuracy, got %q", t1.Spec.GetObjective().GetObjectiveMetricName())
		}
		if len(t1.Spec.ParameterAssignments.Assignments) != 1 ||
			t1.Spec.ParameterAssignments.Assignments[0].Name != "learningRate" ||
			t1.Spec.ParameterAssignments.Assignments[0].Value != "0.01" {
			t.Errorf("unexpected parameter assignments for trial 1: %+v", t1.Spec.ParameterAssignments.Assignments)
		}
		if t1.Status.Condition != katibapi.TrialStatus_SUCCEEDED {
			t.Errorf("expected SUCCEEDED status for trial 1, got %v", t1.Status.Condition)
		}
		if len(t1.Status.Observation.Metrics) != 1 ||
			t1.Status.Observation.Metrics[0].Name != "accuracy" ||
			t1.Status.Observation.Metrics[0].Value != "0.92" {
			t.Errorf("unexpected observation metric for trial 1: %+v", t1.Status.Observation.Metrics)
		}

		// Trial 2: Running
		t2 := req.Trials[1]
		if t2.Spec.GetObjective().GetObjectiveMetricName() != "accuracy" {
			t.Errorf("expected running trial objective metric accuracy, got %q", t2.Spec.GetObjective().GetObjectiveMetricName())
		}
		if t2.Name != "trial-running" {
			t.Errorf("expected trial name 'trial-running', got %q", t2.Name)
		}
		if t2.Status.Condition != katibapi.TrialStatus_RUNNING {
			t.Errorf("expected RUNNING status for trial 2, got %v", t2.Status.Condition)
		}
		if len(t2.Spec.ParameterAssignments.Assignments) != 1 ||
			t2.Spec.ParameterAssignments.Assignments[0].Name != "learningRate" ||
			t2.Spec.ParameterAssignments.Assignments[0].Value != "0.05" {
			t.Errorf("unexpected parameter assignments for trial 2: %+v", t2.Spec.ParameterAssignments.Assignments)
		}
	})
}
