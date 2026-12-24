/*
Copyright 2025 The Kubeflow Authors.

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

package runtime

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/utils/ptr"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/apply"
	"github.com/kubeflow/trainer/v2/pkg/constants"
)

// TrainerPort resolves the rendezvous port for a TrainJob: the torch master port, the JAX
// coordinator port or the XGBoost tracker port, together with the matching containerPort.
// Every framework plugin must take the port from here so that the env vars, the embedded
// addresses and the containerPort never disagree.
//
// Resolution order:
//  1. constants.TrainerPortAnnotation unset or blank: constants.ContainerTrainerPort (upstream default).
//  2. Annotation is an integer in [TrainerPortMin, TrainerPortMax]: that port.
//  3. Annotation is constants.TrainerPortAuto: a stable hash of the TrainJob UID (name as fallback)
//     inside [TrainerPortRangeStart, TrainerPortRangeStart+TrainerPortRangeSize).
//  4. Any other value is an error. ValidateTrainerPort rejects it at admission time; should the
//     webhook be disabled, the error surfaces as a Warning event and the reconcile is retried
//     instead of silently using ContainerTrainerPort.
func TrainerPort(trainJob *trainer.TrainJob) (int32, error) {
	if trainJob == nil {
		return 0, fmt.Errorf("trainJob must not be nil")
	}
	raw, found := trainJob.Annotations[constants.TrainerPortAnnotation]
	if !found {
		return constants.ContainerTrainerPort, nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return constants.ContainerTrainerPort, nil
	}
	if raw == constants.TrainerPortAuto {
		return AutoTrainerPort(string(trainJob.UID), trainJob.Name), nil
	}
	return validateTrainerPortValue(raw)
}

// ValidateTrainerPort rejects a malformed trainer-port annotation at admission time. The TrainJob
// webhook calls it on create and update for every runtime, so a typo is rejected even when no
// framework plugin consumes the annotation. The "auto" form is only checked for spelling here:
// The "auto" form is only checked for spelling when the UID is unavailable; normal API admission
// assigns the UID before validation, allowing template collision checks to use the final port.
func ValidateTrainerPort(trainJob *trainer.TrainJob) field.ErrorList {
	if trainJob == nil {
		return nil
	}
	raw, found := trainJob.Annotations[constants.TrainerPortAnnotation]
	if !found || strings.TrimSpace(raw) == "" {
		return nil
	}
	if _, err := validateTrainerPortValue(raw); err != nil {
		return field.ErrorList{field.Invalid(
			field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation),
			raw, trainerPortValidForms(),
		)}
	}
	return nil
}

// validateTrainerPortValue validates a non-blank annotation value and returns the explicit port it
// denotes. The "auto" form is valid and denotes no fixed port, so it returns 0.
func validateTrainerPortValue(raw string) (int32, error) {
	raw = strings.TrimSpace(raw)
	if raw == constants.TrainerPortAuto {
		return 0, nil
	}
	port, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || port < int64(constants.TrainerPortMin) || port > int64(constants.TrainerPortMax) {
		return 0, fmt.Errorf("invalid value %q for annotation %q: %s",
			raw, constants.TrainerPortAnnotation, trainerPortValidForms())
	}
	return int32(port), nil
}

// trainerPortValidForms is the user-facing explanation of the accepted annotation values. It is
// shared by the admission error and the reconcile-time error so the two cannot drift.
func trainerPortValidForms() string {
	return fmt.Sprintf("must be %q or an integer in [%d, %d]",
		constants.TrainerPortAuto, constants.TrainerPortMin, constants.TrainerPortMax)
}

// AutoTrainerPort returns the deterministic port hashed from uid, falling back to name when uid is
// empty. The same TrainJob always maps to the same port, while different TrainJobs spread across
// the range. The mapping is best-effort: two TrainJobs can hash to the same port and nothing
// detects it, so prefer an explicit port when packing many auto TrainJobs onto one host-network node.
func AutoTrainerPort(uid, name string) int32 {
	key := uid
	if key == "" {
		key = name
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(key)) // hash/fnv never returns an error.
	return constants.TrainerPortRangeStart + int32(hash.Sum32()%uint32(constants.TrainerPortRangeSize))
}

// UpsertTrainerPort declares trainerPort on the trainer container. An entry the runtime template
// declared for the upstream default port is migrated, together with a hostPort that maps the
// default, instead of duplicated, so a host-network pod does not end up reserving both
// ContainerTrainerPort and trainerPort. When the template already declares trainerPort, the
// default-port entry is dropped, and an entry that already matches is left untouched so its name
// and hostPort survive. Only TCP entries are considered. Dropping a named default-port entry is
// refused, because a probe or a Service may still refer to that name.
func UpsertTrainerPort(ports *[]corev1ac.ContainerPortApplyConfiguration, trainerPort int32) error {
	// The slice may still share its backing array with the runtime template, so it is rebuilt
	// instead of being shortened in place: a removed entry must not linger as a zero value.
	isDefaultPort := func(p corev1ac.ContainerPortApplyConfiguration) bool {
		return ptr.Deref(p.ContainerPort, 0) == constants.ContainerTrainerPort && isTCPPort(p)
	}
	hasPort := func(list []corev1ac.ContainerPortApplyConfiguration, port int32) bool {
		return slices.ContainsFunc(list, func(p corev1ac.ContainerPortApplyConfiguration) bool {
			return ptr.Deref(p.ContainerPort, 0) == port && isTCPPort(p)
		})
	}
	switch {
	case hasPort(*ports, trainerPort):
		if trainerPort != constants.ContainerTrainerPort {
			for _, p := range *ports {
				if isDefaultPort(p) && p.Name != nil {
					return fmt.Errorf("resolved trainer port %d is already declared by the runtime template next to the named default port %q; use an explicit port or recreate the TrainJob",
						trainerPort, *p.Name)
				}
			}
			*ports = slices.DeleteFunc(slices.Clone(*ports), isDefaultPort)
		}
	case hasPort(*ports, constants.ContainerTrainerPort):
		*ports = slices.Clone(*ports)
		for i := range *ports {
			if p := &(*ports)[i]; isDefaultPort(*p) {
				p.WithContainerPort(trainerPort)
				if ptr.Deref(p.HostPort, 0) == constants.ContainerTrainerPort {
					p.WithHostPort(trainerPort)
				}
			}
		}
	default:
		apply.UpsertPort(ports, *corev1ac.ContainerPort().WithContainerPort(trainerPort))
	}
	return nil
}

// ValidateTrainerPortTemplate rejects, at admission, a trainer-port annotation whose resolved port
// the runtime template already declares next to the default port. Honoring it would require dropping
// the default entry, which could leave a probe or a Service referring to the name of a port the
// container no longer declares. Templates that only declare the default port are fine: the entry is
// migrated in place at reconcile time, see UpsertTrainerPort.
//
// An "auto" annotation is checked when the API server has assigned a UID; a defensive object with
// an empty UID is skipped because its final port cannot yet be known.
func ValidateTrainerPortTemplate(info *Info, trainJob *trainer.TrainJob) field.ErrorList {
	if trainJob == nil {
		return nil
	}
	raw := strings.TrimSpace(trainJob.Annotations[constants.TrainerPortAnnotation])
	if raw == constants.TrainerPortAuto && trainJob.UID == "" {
		return nil
	}
	port, err := TrainerPort(trainJob)
	if err != nil || port == constants.ContainerTrainerPort || info == nil {
		return nil
	}
	container := info.FindContainerByPodSetAncestorContainerName(constants.AncestorTrainer, constants.Node)
	if container == nil {
		return nil
	}
	hasDefault, hasResolved := false, false
	for _, p := range container.Ports {
		if !isTCPPort(p) {
			continue
		}
		switch ptr.Deref(p.ContainerPort, 0) {
		case constants.ContainerTrainerPort:
			hasDefault = true
		case port:
			hasResolved = true
		}
	}
	if !hasDefault || !hasResolved {
		return nil
	}
	return field.ErrorList{field.Invalid(
		field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation),
		trainJob.Annotations[constants.TrainerPortAnnotation],
		fmt.Sprintf("the runtime template already declares both port %d and port %d; choose a different port",
			constants.ContainerTrainerPort, port),
	)}
}

// isTCPPort reports whether a container port is TCP, which is the API default when the protocol is unset.
func isTCPPort(p corev1ac.ContainerPortApplyConfiguration) bool {
	return ptr.Deref(p.Protocol, corev1.ProtocolTCP) == corev1.ProtocolTCP
}
