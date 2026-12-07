package utils

import (
	"context"
	"fmt"
	"sort"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// reloaderAnnotationPrefix marks the pod template annotations Reloader writes.
const reloaderAnnotationPrefix = "reloader.stakater.com/"

// reloaderEnvPrefix marks the env vars Reloader adds under the env-vars strategy.
const reloaderEnvPrefix = "STAKATER_"

// absentFingerprint is the fingerprint of a workload that does not exist (for example a Job
// between Reloader deleting it and creating it again).
const absentFingerprint = "<absent>"

// podTemplateFingerprint returns a value that changes whenever Reloader reloads a workload
// through its pod template, under either reload strategy: a reloader.stakater.com/*
// annotation or a STAKATER_* env var (containers and init containers) changes or appears.
// Nothing else on the template affects it.
func podTemplateFingerprint(tpl *corev1.PodTemplateSpec) string {
	var parts []string
	for k, v := range tpl.Annotations {
		if strings.HasPrefix(k, reloaderAnnotationPrefix) {
			parts = append(parts, "a:"+k+"="+v)
		}
	}
	add := func(kind string, containers []corev1.Container) {
		for _, c := range containers {
			for _, e := range c.Env {
				if strings.HasPrefix(e.Name, reloaderEnvPrefix) {
					parts = append(parts, kind+":"+c.Name+"/"+e.Name+"="+e.Value)
				}
			}
		}
	}
	add("c", tpl.Spec.Containers)
	add("i", tpl.Spec.InitContainers)
	sort.Strings(parts)
	return strings.Join(parts, ";")
}

// triggeredJobNames returns, sorted, the Jobs that Reloader created from the CronJob.
// Reloader marks them with the cronjob.kubernetes.io/instantiate annotation; scheduled
// runs do not have it.
func triggeredJobNames(cronJobName string, jobs []batchv1.Job) []string {
	var names []string
	for i := range jobs {
		job := &jobs[i]
		if IsTriggeredJobForCronJob(cronJobName)(job) {
			names = append(names, job.Name)
		}
	}
	sort.Strings(names)
	return names
}

// Fingerprint implementations. Each returns a value that changes whenever Reloader reloads
// the workload, whatever the strategy, so a negative check can't pass by watching a signal
// that Reloader never changes.

// Fingerprint returns the Deployment's reload fingerprint.
func (a *DeploymentAdapter) Fingerprint(ctx context.Context, namespace, name string) (string, error) {
	d, err := a.client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fingerprintError(err)
	}
	return podTemplateFingerprint(&d.Spec.Template), nil
}

// Fingerprint returns the DaemonSet's reload fingerprint.
func (a *DaemonSetAdapter) Fingerprint(ctx context.Context, namespace, name string) (string, error) {
	d, err := a.client.AppsV1().DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fingerprintError(err)
	}
	return podTemplateFingerprint(&d.Spec.Template), nil
}

// Fingerprint returns the StatefulSet's reload fingerprint.
func (a *StatefulSetAdapter) Fingerprint(ctx context.Context, namespace, name string) (string, error) {
	s, err := a.client.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fingerprintError(err)
	}
	return podTemplateFingerprint(&s.Spec.Template), nil
}

// Fingerprint returns the Job's reload fingerprint. Reloader reloads a Job by deleting it and
// creating it again, so the UID is part of it.
func (a *JobAdapter) Fingerprint(ctx context.Context, namespace, name string) (string, error) {
	j, err := a.client.BatchV1().Jobs(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fingerprintError(err)
	}
	return "uid:" + string(j.UID) + ";" + podTemplateFingerprint(&j.Spec.Template), nil
}

// Fingerprint returns the CronJob's reload fingerprint. Reloader reloads a CronJob by creating
// a Job from it, so the Jobs it created are part of it.
func (a *CronJobAdapter) Fingerprint(ctx context.Context, namespace, name string) (string, error) {
	cj, err := a.client.BatchV1().CronJobs(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fingerprintError(err)
	}
	jobs, err := a.client.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", err
	}
	return "jobs:" + strings.Join(triggeredJobNames(name, jobs.Items), ",") + ";" +
		podTemplateFingerprint(&cj.Spec.JobTemplate.Spec.Template), nil
}

// Fingerprint returns the Rollout's reload fingerprint. With the restart strategy Reloader
// sets spec.restartAt instead of changing the template, so that is part of it.
func (a *ArgoRolloutAdapter) Fingerprint(ctx context.Context, namespace, name string) (string, error) {
	r, err := a.rolloutsClient.ArgoprojV1alpha1().Rollouts(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fingerprintError(err)
	}
	restartAt := ""
	if r.Spec.RestartAt != nil {
		restartAt = r.Spec.RestartAt.UTC().String()
	}
	return "restartAt:" + restartAt + ";" + podTemplateFingerprint(&r.Spec.Template), nil
}

// Fingerprint returns the DeploymentConfig's reload fingerprint.
func (a *DeploymentConfigAdapter) Fingerprint(ctx context.Context, namespace, name string) (string, error) {
	dc, err := a.openshiftClient.AppsV1().DeploymentConfigs(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fingerprintError(err)
	}
	if dc.Spec.Template == nil {
		return "", nil
	}
	return podTemplateFingerprint(dc.Spec.Template), nil
}

func fingerprintError(err error) (string, error) {
	if apierrors.IsNotFound(err) {
		return absentFingerprint, nil
	}
	return "", fmt.Errorf("reading reload fingerprint: %w", err)
}
