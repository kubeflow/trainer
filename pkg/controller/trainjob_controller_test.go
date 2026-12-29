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

package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/client-go/tools/events"
	"k8s.io/klog/v2/ktesting"
	clocktesting "k8s.io/utils/clock/testing"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"
	jobsetv1alpha2ac "sigs.k8s.io/jobset/client-go/applyconfiguration/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	jobruntimes "github.com/kubeflow/trainer/v2/pkg/runtime"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

// TestReconcileDeadline covers the activeDeadlineSeconds arithmetic in isolation.
// The integration suite already asserts the resulting conditions, but it polls with
// Eventually/Consistently and never inspects the returned ctrl.Result, so the requeue
// delay itself is only observable here, where the clock is fake and the result exact.
func TestReconcileDeadline(t *testing.T) {
	// created is the TrainJob creation timestamp every case is anchored on. Truncated to
	// the second because metav1.Time serializes at second granularity.
	created := metav1.NewTime(time.Now().Truncate(time.Second))
	resumed := metav1.NewTime(created.Add(time.Hour))

	failedCondition := metav1.Condition{
		Type:    trainer.TrainJobFailed,
		Status:  metav1.ConditionTrue,
		Message: constants.TrainJobDeadlineExceededMessage,
		Reason:  trainer.TrainJobDeadlineExceededReason,
	}
	resumedCondition := metav1.Condition{
		Type:               trainer.TrainJobSuspended,
		Status:             metav1.ConditionFalse,
		Message:            constants.TrainJobResumedMessage,
		Reason:             trainer.TrainJobResumedReason,
		LastTransitionTime: resumed,
	}

	cases := map[string]struct {
		trainJob *trainer.TrainJob
		// jobSet, when set, is the child JobSet seeded into the fake client.
		jobSet *jobsetv1alpha2.JobSet
		// now is the instant the fake clock reports.
		now time.Time

		wantResult     ctrl.Result
		wantConditions []metav1.Condition
		// wantJobSet is true when the child JobSet must survive the reconciliation.
		wantJobSet bool
	}{
		"deadline exceeded fails the TrainJob and deletes the child JobSet": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deadline-job").
				CreationTimestamp(created).
				ActiveDeadlineSeconds(60).
				Obj(),
			jobSet:         utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "deadline-job").Obj(),
			now:            created.Add(61 * time.Second),
			wantResult:     ctrl.Result{},
			wantConditions: []metav1.Condition{failedCondition},
		},
		"deadline exceeded still fails the TrainJob when the child JobSet is already gone": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deadline-job").
				CreationTimestamp(created).
				ActiveDeadlineSeconds(60).
				Obj(),
			now:            created.Add(61 * time.Second),
			wantResult:     ctrl.Result{},
			wantConditions: []metav1.Condition{failedCondition},
		},
		"active deadline requeues after exactly the remaining duration": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deadline-job").
				CreationTimestamp(created).
				ActiveDeadlineSeconds(60).
				Obj(),
			jobSet:     utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "deadline-job").Obj(),
			now:        created.Add(20 * time.Second),
			wantResult: ctrl.Result{RequeueAfter: 40 * time.Second},
			wantJobSet: true,
		},
		"requeue is floored at one second when the deadline is exactly now": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deadline-job").
				CreationTimestamp(created).
				ActiveDeadlineSeconds(60).
				Obj(),
			// now.After(deadline) is false on equality, so the remaining duration is
			// zero and must be clamped rather than requeued immediately.
			now:        created.Add(60 * time.Second),
			wantResult: ctrl.Result{RequeueAfter: time.Second},
		},
		"deadline is measured from the resume transition rather than the creation timestamp": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deadline-job").
				CreationTimestamp(created).
				ActiveDeadlineSeconds(60).
				Conditions(resumedCondition).
				Obj(),
			// An hour past creation, but only 20s past the resume, so the job is still
			// well within its deadline.
			now:            resumed.Add(20 * time.Second),
			wantResult:     ctrl.Result{RequeueAfter: 40 * time.Second},
			wantConditions: []metav1.Condition{resumedCondition},
		},
		"zero creation timestamp leaves the TrainJob untouched": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deadline-job").
				ActiveDeadlineSeconds(60).
				Obj(),
			now:        created.Add(time.Hour),
			wantResult: ctrl.Result{},
		},
		"no deadline configured leaves the TrainJob untouched": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deadline-job").
				CreationTimestamp(created).
				Obj(),
			now:        created.Add(time.Hour),
			wantResult: ctrl.Result{},
		},
		"suspended TrainJob does not start the deadline timer": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deadline-job").
				CreationTimestamp(created).
				ActiveDeadlineSeconds(60).
				Suspend(true).
				Obj(),
			jobSet:     utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "deadline-job").Obj(),
			now:        created.Add(time.Hour),
			wantResult: ctrl.Result{},
			wantJobSet: true,
		},
		"finished TrainJob is not failed again once the deadline passes": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deadline-job").
				CreationTimestamp(created).
				ActiveDeadlineSeconds(60).
				Conditions(metav1.Condition{
					Type:   trainer.TrainJobComplete,
					Status: metav1.ConditionTrue,
					Reason: "Complete",
				}).
				Obj(),
			jobSet: utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "deadline-job").Obj(),
			now:    created.Add(time.Hour),
			wantConditions: []metav1.Condition{{
				Type:   trainer.TrainJobComplete,
				Status: metav1.ConditionTrue,
				Reason: "Complete",
			}},
			wantResult: ctrl.Result{},
			wantJobSet: true,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)

			builder := utiltesting.NewClientBuilder().WithObjects(tc.trainJob)
			if tc.jobSet != nil {
				builder = builder.WithObjects(tc.jobSet)
			}
			cli := builder.Build()

			r := &TrainJobReconciler{
				client: cli,
				clock:  clocktesting.NewFakePassiveClock(tc.now),
			}

			gotResult := r.reconcileDeadline(ctx, tc.trainJob)

			if diff := cmp.Diff(tc.wantResult, gotResult); len(diff) != 0 {
				t.Errorf("Unexpected ctrl.Result (-want, +got): \n%s", diff)
			}
			if diff := cmp.Diff(tc.wantConditions, tc.trainJob.Status.Conditions,
				cmpopts.IgnoreFields(metav1.Condition{}, "LastTransitionTime"),
			); len(diff) != 0 {
				t.Errorf("Unexpected TrainJob conditions (-want, +got): \n%s", diff)
			}

			// reconcileDeadline deletes the child JobSet by name, so absence is the
			// signal that the deadline path ran to completion.
			gotJobSetErr := cli.Get(ctx, client.ObjectKey{
				Namespace: metav1.NamespaceDefault,
				Name:      tc.trainJob.Name,
			}, &jobsetv1alpha2.JobSet{})
			switch {
			case tc.wantJobSet && gotJobSetErr != nil:
				t.Errorf("Expected the child JobSet to be preserved, got error: %v", gotJobSetErr)
			case !tc.wantJobSet && !apierrors.IsNotFound(gotJobSetErr):
				t.Errorf("Expected the child JobSet to be absent, got error: %v", gotJobSetErr)
			}
		})
	}
}

// TestReconcileUnsupportedRuntime covers the branch where spec.runtimeRef resolves to no
// registered runtime. The reconciler reports that with a failed condition, so it must not
// also derive the status from the runtime it did not find.
func TestReconcileUnsupportedRuntime(t *testing.T) {
	_, ctx := ktesting.NewTestContext(t)

	trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "unsupported-job").
		RuntimeRef(schema.GroupVersionKind{
			Group: "example.com",
			Kind:  "NoSuchRuntime",
		}, "no-such-runtime").
		Obj()

	cli := utiltesting.NewClientBuilder().
		WithObjects(trainJob).
		WithStatusSubresource(trainJob).
		Build()

	r := &TrainJobReconciler{
		client:   cli,
		recorder: events.NewFakeRecorder(1),
		clock:    clocktesting.NewFakePassiveClock(time.Now()),
		// Empty registry: nothing matches the runtimeRef above.
		runtimes: map[string]jobruntimes.Runtime{},
	}

	_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(trainJob)})
	if err == nil {
		t.Fatal("Expected an error for the unsupported runtime, got nil")
	}

	var got trainer.TrainJob
	if getErr := cli.Get(ctx, client.ObjectKeyFromObject(trainJob), &got); getErr != nil {
		t.Fatalf("Unexpected error getting the TrainJob: %v", getErr)
	}
	wantConditions := []metav1.Condition{{
		Type:    trainer.TrainJobFailed,
		Status:  metav1.ConditionTrue,
		Message: "unsupported runtime: NoSuchRuntime.example.com",
		Reason:  trainer.TrainJobRuntimeNotSupportedReason,
	}}
	if diff := cmp.Diff(wantConditions, got.Status.Conditions,
		cmpopts.IgnoreFields(metav1.Condition{}, "LastTransitionTime", "ObservedGeneration"),
	); len(diff) != 0 {
		t.Errorf("Unexpected TrainJob conditions (-want, +got): \n%s", diff)
	}
}

// TestReconcileDeletingTrainJob ensures a TrainJob being deleted is not reconciled. With
// foreground deletion, the TrainJob stays visible until its dependents are gone, so
// reconciling it would re-create the JobSet that the garbage collector just removed.
func TestReconcileDeletingTrainJob(t *testing.T) {
	_, ctx := ktesting.NewTestContext(t)

	trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "deleting-job").
		RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.TrainingRuntimeKind), "test-runtime").
		Obj()
	// The fake client only accepts objects with a deletionTimestamp if they carry a finalizer,
	// which is what the API server does for foreground deletion.
	trainJob.Finalizers = []string{metav1.FinalizerDeleteDependents}
	trainJob.DeletionTimestamp = ptr.To(metav1.NewTime(time.Now().Truncate(time.Second)))

	var applyCalled bool
	cli := utiltesting.NewClientBuilder().
		WithObjects(trainJob).
		WithStatusSubresource(trainJob).
		WithInterceptorFuncs(interceptor.Funcs{
			Apply: func(context.Context, client.WithWatch, apiruntime.ApplyConfiguration, ...client.ApplyOption) error {
				applyCalled = true
				return nil
			},
		}).
		Build()

	fr := &fakeRuntime{
		objsToApply: []apiruntime.ApplyConfiguration{
			corev1ac.ConfigMap("to-apply", metav1.NamespaceDefault),
		},
	}
	r := &TrainJobReconciler{
		client:   cli,
		recorder: events.NewFakeRecorder(1),
		clock:    clocktesting.NewFakePassiveClock(time.Now()),
		runtimes: map[string]jobruntimes.Runtime{
			jobruntimes.RuntimeRefToRuntimeRegistryKey(trainJob.Spec.RuntimeRef): fr,
		},
	}

	result, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(trainJob)})
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if diff := cmp.Diff(ctrl.Result{}, result); len(diff) != 0 {
		t.Errorf("Unexpected result (-want, +got): \n%s", diff)
	}
	if fr.newObjectsCalled {
		t.Error("Expected NewObjects not to be called for a TrainJob being deleted")
	}
	if fr.deleteObjectsCalled {
		t.Error("Expected DeleteObjects not to be called for a TrainJob being deleted")
	}
	if applyCalled {
		t.Error("Expected client.Apply not to be called for a TrainJob being deleted")
	}
}

func TestDeadlineAfterRejectedResume(t *testing.T) {
	_, ctx := ktesting.NewTestContext(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := clocktesting.NewFakeClock(start)
	trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "resume").
		UID("trainjob-uid").
		RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.TrainingRuntimeKind), "test-runtime").
		CreationTimestamp(metav1.NewTime(start.Add(-time.Hour))).
		ActiveDeadlineSeconds(60).
		Suspend(false).
		Conditions(metav1.Condition{Type: trainer.TrainJobSuspended, Status: metav1.ConditionTrue, Reason: trainer.TrainJobSuspendedReason}).
		Obj()
	key := client.ObjectKeyFromObject(trainJob)
	child := utiltesting.MakeJobSetWrapper(key.Namespace, key.Name).Suspend(true).Obj()
	child.OwnerReferences = []metav1.OwnerReference{
		*metav1.NewControllerRef(trainJob, trainer.SchemeGroupVersion.WithKind("TrainJob")),
	}
	rejected := errors.New("JobSet resume rejected")
	applyErr := rejected
	var lookupErr error
	cli := utiltesting.NewClientBuilder().WithObjects(trainJob, child).WithStatusSubresource(trainJob).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*jobsetv1alpha2.JobSet); ok && lookupErr != nil {
					return lookupErr
				}
				return c.Get(ctx, key, obj, opts...)
			},
			Apply: func(ctx context.Context, c client.WithWatch, obj apiruntime.ApplyConfiguration, _ ...client.ApplyOption) error {
				if applyErr != nil {
					return applyErr
				}
				if err := c.Get(ctx, key, child); err != nil {
					return err
				}
				child.Spec.Suspend = obj.(*jobsetv1alpha2ac.JobSetApplyConfiguration).Spec.Suspend
				return c.Update(ctx, child)
			},
		}).Build()
	fr := &fakeRuntime{objsToApply: []apiruntime.ApplyConfiguration{
		jobsetv1alpha2ac.JobSet(key.Name, key.Namespace).WithSpec(jobsetv1alpha2ac.JobSetSpec().WithSuspend(false)),
	}}
	r := &TrainJobReconciler{
		client:   cli,
		clock:    clock,
		recorder: events.NewFakeRecorder(10),
		runtimes: map[string]jobruntimes.Runtime{jobruntimes.RuntimeRefToRuntimeRegistryKey(trainJob.Spec.RuntimeRef): fr},
	}
	check := func(elapsed time.Duration, wantErr error, remaining time.Duration, suspended bool) {
		t.Helper()
		clock.SetTime(start.Add(elapsed))
		result, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
		lookupErr = nil // Allow the assertions to read the stored JobSet.
		if !errors.Is(err, wantErr) || result.RequeueAfter != remaining {
			t.Fatalf("at %v: got (%v, %v), want (%v, %v)", elapsed, result.RequeueAfter, err, remaining, wantErr)
		}
		got := &trainer.TrainJob{}
		if err := cli.Get(ctx, key, got); err != nil {
			t.Fatal(err)
		}
		cond := meta.FindStatusCondition(got.Status.Conditions, trainer.TrainJobSuspended)
		if meta.IsStatusConditionTrue(got.Status.Conditions, trainer.TrainJobFailed) || cond == nil ||
			(suspended && cond.Status != metav1.ConditionTrue) ||
			(!suspended && (cond.Status != metav1.ConditionFalse || cond.Reason != trainer.TrainJobResumedReason)) {
			t.Fatalf("at %v: unexpected conditions: %+v", elapsed, got.Status.Conditions)
		}
		if err := cli.Get(ctx, key, child); err != nil {
			t.Fatal(err)
		}
		if !ptr.Equal(child.Spec.Suspend, ptr.To(suspended)) {
			t.Fatalf("at %v: expected JobSet suspend=%t", elapsed, suspended)
		}
	}
	// A rejected resume must not consume the deadline, even across multiple retries.
	check(0, rejected, 0, true)
	lookupErr = errors.New("JobSet lookup failed")
	check(61*time.Second, rejected, 0, true)
	check(62*time.Second, rejected, 0, true)
	// Once the JobSet is active, an independent cleanup error must not pause the timer.
	applyErr = nil
	fr.deleteObjectsErr = errors.New("cleanup failed")
	check(75*time.Second, fr.deleteObjectsErr, time.Minute, false)
	fr.deleteObjectsErr = nil
	check(90*time.Second, nil, 45*time.Second, false)
}

func TestDeadlineAfterResumeWithoutOwnedJobSet(t *testing.T) {
	cases := map[string]struct {
		jobSets []client.Object
	}{
		// Created suspended, so its JobSet was never created, then resumed.
		"no JobSet": {},
		// A JobSet with the same name that the TrainJob does not control.
		"JobSet not controlled by the TrainJob": {
			jobSets: []client.Object{utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "resume").Suspend(true).Obj()},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			clock := clocktesting.NewFakeClock(start)
			trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "resume").
				UID("trainjob-uid").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.TrainingRuntimeKind), "test-runtime").
				CreationTimestamp(metav1.NewTime(start.Add(-time.Hour))).
				ActiveDeadlineSeconds(60).
				Suspend(false).
				Conditions(metav1.Condition{Type: trainer.TrainJobSuspended, Status: metav1.ConditionTrue, Reason: trainer.TrainJobSuspendedReason}).
				Obj()
			key := client.ObjectKeyFromObject(trainJob)
			cli := utiltesting.NewClientBuilder().WithObjects(append(tc.jobSets, trainJob)...).WithStatusSubresource(trainJob).Build()
			fr := &fakeRuntime{newObjectsErr: errors.New("building objects failed")}
			r := &TrainJobReconciler{
				client:   cli,
				clock:    clock,
				recorder: events.NewFakeRecorder(10),
				runtimes: map[string]jobruntimes.Runtime{jobruntimes.RuntimeRefToRuntimeRegistryKey(trainJob.Spec.RuntimeRef): fr},
			}
			reconcile := func(elapsed time.Duration) *trainer.TrainJob {
				t.Helper()
				clock.SetTime(start.Add(elapsed))
				if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); !errors.Is(err, fr.newObjectsErr) {
					t.Fatalf("at %v: got error %v, want %v", elapsed, err, fr.newObjectsErr)
				}
				got := &trainer.TrainJob{}
				if err := cli.Get(ctx, key, got); err != nil {
					t.Fatal(err)
				}
				return got
			}
			// No JobSet of this TrainJob can still be resuming, so the resume starts the
			// deadline even though NewObjects keeps failing.
			if got := reconcile(0); meta.IsStatusConditionTrue(got.Status.Conditions, trainer.TrainJobFailed) ||
				!meta.IsStatusConditionFalse(got.Status.Conditions, trainer.TrainJobSuspended) {
				t.Fatalf("after resume: unexpected conditions: %+v", got.Status.Conditions)
			}
			got := reconcile(61 * time.Second)
			if cond := meta.FindStatusCondition(got.Status.Conditions, trainer.TrainJobFailed); cond == nil ||
				cond.Status != metav1.ConditionTrue || cond.Reason != trainer.TrainJobDeadlineExceededReason {
				t.Fatalf("after the deadline: unexpected conditions: %+v", got.Status.Conditions)
			}
		})
	}
}

// fakeRuntime is a minimal jobruntimes.Runtime stub that records whether NewObjects and
// DeleteObjects were invoked, without needing a real TrainingRuntime/ClusterTrainingRuntime
// or plugin registry. newObjectsErr/deleteObjectsErr let tests exercise error propagation
// from each without a real plugin returning one.
type fakeRuntime struct {
	// Embedded so only the methods reconcileObjects calls are implemented; any other call panics.
	jobruntimes.Runtime

	objsToApply      []apiruntime.ApplyConfiguration
	objsToDelete     []client.Object
	newObjectsErr    error
	deleteObjectsErr error

	newObjectsCalled    bool
	deleteObjectsCalled bool
}

func (f *fakeRuntime) TrainJobStatus(context.Context, *trainer.TrainJob) (*trainer.TrainJobStatus, error) {
	return nil, nil
}

func (f *fakeRuntime) NewObjects(context.Context, *trainer.TrainJob) ([]apiruntime.ApplyConfiguration, error) {
	f.newObjectsCalled = true
	return f.objsToApply, f.newObjectsErr
}

func (f *fakeRuntime) DeleteObjects(context.Context, *trainer.TrainJob) ([]client.Object, error) {
	f.deleteObjectsCalled = true
	return f.objsToDelete, f.deleteObjectsErr
}

// TestReconcileObjects covers the branch between materializing new objects and cleaning up
// stale ones in isolation, independently of any concrete plugin.
func TestReconcileObjects(t *testing.T) {
	runningTrainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-trainjob").Obj()
	suspendedTrainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-trainjob").
		Suspend(true).
		Obj()
	failedTrainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-trainjob").
		Conditions(metav1.Condition{Type: trainer.TrainJobFailed, Status: metav1.ConditionTrue}).
		Obj()

	errNewObjects := errors.New("newObjects failed")
	errApply := errors.New("apply failed")
	errDeleteObjects := errors.New("deleteObjects failed")
	errClientDelete := errors.New("client delete failed")

	toDeleteObj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "to-delete", Namespace: metav1.NamespaceDefault}}
	toApplyObjs := []apiruntime.ApplyConfiguration{corev1ac.ConfigMap("to-apply", metav1.NamespaceDefault)}

	cases := map[string]struct {
		trainJob         *trainer.TrainJob
		objsToApply      []apiruntime.ApplyConfiguration
		objsToDelete     []client.Object
		seedObjs         []client.Object
		newObjectsErr    error
		deleteObjectsErr error
		applyErr         error
		clientDeleteErr  error

		wantNewObjsCalled bool
		wantApplyCalled   bool
		wantDeleteCalled  bool
		wantDeleted       bool
		wantErr           error
	}{
		"running TrainJob applies new objects": {
			trainJob:          runningTrainJob,
			objsToApply:       toApplyObjs,
			wantNewObjsCalled: true,
			wantApplyCalled:   true,
		},
		"suspended TrainJob is not finished, so it still materializes new objects alongside cleanup": {
			trainJob:          suspendedTrainJob,
			objsToApply:       toApplyObjs,
			objsToDelete:      []client.Object{toDeleteObj},
			seedObjs:          []client.Object{toDeleteObj},
			wantNewObjsCalled: true,
			wantApplyCalled:   true,
			wantDeleteCalled:  true,
			wantDeleted:       true,
		},
		"failed TrainJob skips materializing new objects but still cleans up": {
			trainJob:         failedTrainJob,
			objsToApply:      toApplyObjs,
			objsToDelete:     []client.Object{toDeleteObj},
			seedObjs:         []client.Object{toDeleteObj},
			wantDeleteCalled: true,
			wantDeleted:      true,
		},
		"cleanup tolerates an object that is already gone": {
			trainJob: failedTrainJob,
			objsToDelete: []client.Object{
				&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "already-gone", Namespace: metav1.NamespaceDefault}},
			},
			wantDeleteCalled: true,
		},
		"NewObjects error does not block cleanup, and is still returned": {
			trainJob:          runningTrainJob,
			newObjectsErr:     errNewObjects,
			objsToDelete:      []client.Object{toDeleteObj},
			seedObjs:          []client.Object{toDeleteObj},
			wantNewObjsCalled: true,
			wantDeleteCalled:  true,
			wantDeleted:       true,
			wantErr:           errNewObjects,
		},
		"Apply error does not block cleanup, and is still returned": {
			trainJob:          runningTrainJob,
			objsToApply:       toApplyObjs,
			applyErr:          errApply,
			objsToDelete:      []client.Object{toDeleteObj},
			seedObjs:          []client.Object{toDeleteObj},
			wantNewObjsCalled: true,
			wantApplyCalled:   true,
			wantDeleteCalled:  true,
			wantDeleted:       true,
			wantErr:           errApply,
		},
		"DeleteObjects error is propagated": {
			trainJob:          runningTrainJob,
			deleteObjectsErr:  errDeleteObjects,
			wantNewObjsCalled: true,
			wantErr:           errDeleteObjects,
		},
		"client.Delete error is propagated": {
			trainJob:         failedTrainJob,
			objsToDelete:     []client.Object{toDeleteObj},
			seedObjs:         []client.Object{toDeleteObj},
			clientDeleteErr:  errClientDelete,
			wantDeleteCalled: true,
			wantErr:          errClientDelete,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			ctx, cancel := context.WithCancel(ctx)
			t.Cleanup(cancel)

			var applyCalled, deleteCalled bool
			cli := utiltesting.NewClientBuilder().
				WithObjects(tc.seedObjs...).
				WithInterceptorFuncs(interceptor.Funcs{
					Apply: func(_ context.Context, _ client.WithWatch, _ apiruntime.ApplyConfiguration, _ ...client.ApplyOption) error {
						applyCalled = true
						return tc.applyErr
					},
					Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
						deleteCalled = true
						if tc.clientDeleteErr != nil {
							return tc.clientDeleteErr
						}
						return c.Delete(ctx, obj, opts...)
					},
				}).
				Build()
			fr := &fakeRuntime{
				objsToApply:      tc.objsToApply,
				objsToDelete:     tc.objsToDelete,
				newObjectsErr:    tc.newObjectsErr,
				deleteObjectsErr: tc.deleteObjectsErr,
			}
			r := &TrainJobReconciler{client: cli}

			err := r.reconcileObjects(ctx, fr, tc.trainJob)
			if diff := cmp.Diff(tc.wantErr, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error (-want, +got): %s", diff)
			}

			// DeleteObjects must run on every call, regardless of the TrainJob's status.
			if !fr.deleteObjectsCalled {
				t.Error("Expected DeleteObjects to be called")
			}
			if fr.newObjectsCalled != tc.wantNewObjsCalled {
				t.Errorf("NewObjects called = %v, want %v", fr.newObjectsCalled, tc.wantNewObjsCalled)
			}
			if applyCalled != tc.wantApplyCalled {
				t.Errorf("client.Apply called = %v, want %v", applyCalled, tc.wantApplyCalled)
			}
			if deleteCalled != tc.wantDeleteCalled {
				t.Errorf("client.Delete called = %v, want %v", deleteCalled, tc.wantDeleteCalled)
			}
			for _, obj := range tc.objsToDelete {
				getErr := cli.Get(ctx, client.ObjectKeyFromObject(obj), &corev1.ConfigMap{})
				if tc.wantDeleted && !apierrors.IsNotFound(getErr) {
					t.Errorf("Expected %s to be deleted, got error: %v", obj.GetName(), getErr)
				}
			}
		})
	}
}
