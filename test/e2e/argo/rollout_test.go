package argo

import (
	"time"

	rolloutv1alpha1 "github.com/argoproj/argo-rollouts/pkg/apis/rollouts/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/stakater/Reloader/test/e2e/utils"
)

// revisionAnnotation is set by Argo Rollouts and goes up by one for each new revision.
const revisionAnnotation = "rollout.argoproj.io/revision"

// Note: Basic Argo Rollout reload tests (ConfigMap, Secret, auto=true, volume mounts, label-only negative)
// are covered by core/workloads_test.go with Label("argo").
// This file contains only Argo-specific tests that cannot be parameterized.

var _ = Describe("Argo Rollout Strategy Tests", func() {
	var (
		rolloutName   string
		configMapName string
		adapter       *utils.ArgoRolloutAdapter
	)

	BeforeEach(func() {
		rolloutName = utils.RandName("rollout")
		configMapName = utils.RandName("cm")
		adapter = utils.NewArgoRolloutAdapter(rolloutsClient)
	})

	AfterEach(func() {
		_ = utils.DeleteRollout(ctx, rolloutsClient, testNamespace, rolloutName)
		_ = utils.DeleteConfigMap(ctx, kubeClient, testNamespace, configMapName)
	})

	Context("Rollout strategy annotation", func() {
		It("should use default rollout strategy (annotation-based reload)", func() {
			By("Creating a ConfigMap")
			_, err := utils.CreateConfigMap(ctx, kubeClient, testNamespace, configMapName,
				map[string]string{"key": "initial"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Creating an Argo Rollout with auto=true (default strategy)")
			_, err = utils.CreateRollout(ctx, rolloutsClient, testNamespace, rolloutName,
				utils.WithRolloutConfigMapEnvFrom(configMapName),
				utils.WithRolloutAnnotations(utils.BuildAutoTrueAnnotation()),
			)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Rollout to be ready")
			err = adapter.WaitReady(ctx, testNamespace, rolloutName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())

			// Capture the reload-annotation baseline before the trigger to avoid the
			// TOCTOU race where Reloader reloads before WaitReloaded records its baseline.
			priorReload, err := adapter.GetPodTemplateAnnotation(ctx, testNamespace, rolloutName, utils.AnnotationLastReloadedFrom)
			Expect(err).NotTo(HaveOccurred())

			By("Updating the ConfigMap")
			err = utils.UpdateConfigMap(ctx, kubeClient, testNamespace, configMapName, map[string]string{"key": "updated"})
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Rollout to be reloaded with annotation")
			reloaded, err := adapter.WaitReloadedFrom(ctx, testNamespace, rolloutName,
				utils.AnnotationLastReloadedFrom, priorReload, utils.ReloadTimeout)
			Expect(err).NotTo(HaveOccurred())
			Expect(reloaded).To(BeTrue(), "Argo Rollout should be reloaded with default rollout strategy")
		})

		It("should use restart strategy when specified (sets restartAt field)", func() {
			By("Creating a ConfigMap")
			_, err := utils.CreateConfigMap(ctx, kubeClient, testNamespace, configMapName,
				map[string]string{"key": "initial"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Creating an Argo Rollout with restart strategy annotation")
			_, err = utils.CreateRollout(ctx, rolloutsClient, testNamespace, rolloutName,
				utils.WithRolloutConfigMapEnvFrom(configMapName),
				utils.WithRolloutAnnotations(utils.BuildAutoTrueAnnotation()),
				utils.WithRolloutObjectAnnotations(utils.BuildRolloutRestartStrategyAnnotation()),
			)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Rollout to be ready")
			err = adapter.WaitReady(ctx, testNamespace, rolloutName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())

			By("Updating the ConfigMap")
			err = utils.UpdateConfigMap(ctx, kubeClient, testNamespace, configMapName, map[string]string{"key": "updated"})
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Rollout to have restartAt field set")
			restarted, err := adapter.WaitRestartAt(ctx, testNamespace, rolloutName, utils.ReloadTimeout)
			Expect(err).NotTo(HaveOccurred())
			Expect(restarted).To(BeTrue(), "Argo Rollout should have restartAt field set with restart strategy")
		})
	})

	Context("Rollout with workloadRef", func() {
		// deploy creates a Rollout that takes its pod template from a Deployment, and waits for it.
		deploy := func(deploymentAnnotations, rolloutAnnotations map[string]string) {
			By("Creating a ConfigMap")
			_, err := utils.CreateConfigMap(ctx, kubeClient, testNamespace, configMapName,
				map[string]string{"key": "initial"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Creating a Deployment and an Argo Rollout that references it")
			_, err = utils.CreateDeployment(ctx, kubeClient, testNamespace, rolloutName,
				utils.WithReplicas(0),
				utils.WithConfigMapEnvFrom(configMapName),
				utils.WithAnnotations(deploymentAnnotations),
			)
			Expect(err).NotTo(HaveOccurred())
			_, err = utils.CreateRollout(ctx, rolloutsClient, testNamespace, rolloutName,
				utils.WithRolloutWorkloadRef(rolloutName),
				utils.WithRolloutAnnotations(utils.BuildAutoTrueAnnotation()),
				utils.WithRolloutObjectAnnotations(rolloutAnnotations),
			)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Rollout to be ready")
			err = adapter.WaitReady(ctx, testNamespace, rolloutName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())
		}

		getRollout := func(g Gomega) *rolloutv1alpha1.Rollout {
			rollout, err := rolloutsClient.ArgoprojV1alpha1().Rollouts(testNamespace).Get(ctx, rolloutName, metav1.GetOptions{})
			g.Expect(err).NotTo(HaveOccurred())
			return rollout
		}

		getPods := func(g Gomega) []corev1.Pod {
			pods, err := kubeClient.CoreV1().Pods(testNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + rolloutName})
			g.Expect(err).NotTo(HaveOccurred())
			return pods.Items
		}

		AfterEach(func() {
			_ = utils.DeleteDeployment(ctx, kubeClient, testNamespace, rolloutName)
		})

		It("should restart without a new revision, even if the Deployment is annotated too", func() {
			deploy(utils.BuildAutoTrueAnnotation(), utils.BuildRolloutRestartStrategyAnnotation())
			oldPods := getPods(Default)
			Expect(oldPods).To(HaveLen(1))
			// Argo Rollouts skips pods created in the same second as spec.restartAt.
			time.Sleep(time.Until(oldPods[0].CreationTimestamp.Add(2 * time.Second)))

			By("Updating the ConfigMap")
			err := utils.UpdateConfigMap(ctx, kubeClient, testNamespace, configMapName, map[string]string{"key": "updated"})
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for the pod to be replaced")
			Eventually(func(g Gomega) {
				pods := getPods(g)
				g.Expect(pods).To(HaveLen(1))
				g.Expect(pods[0].UID).NotTo(Equal(oldPods[0].UID))
			}, utils.WorkloadReadyTimeout, "1s").Should(Succeed())

			By("Checking that no new revision was created")
			rollout := getRollout(Default)
			Expect(rollout.Spec.RestartAt).NotTo(BeNil())
			Expect(rollout.Annotations).To(HaveKeyWithValue(revisionAnnotation, "1"))
		})

		It("should start a new revision with the default strategy", func() {
			deploy(nil, nil)

			By("Updating the ConfigMap")
			err := utils.UpdateConfigMap(ctx, kubeClient, testNamespace, configMapName, map[string]string{"key": "updated"})
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for the new revision")
			Eventually(func(g Gomega) {
				rollout := getRollout(g)
				g.Expect(rollout.Annotations).To(HaveKeyWithValue(revisionAnnotation, "2"))
				g.Expect(rollout.Spec.RestartAt).To(BeNil())
			}, utils.ReloadTimeout, "1s").Should(Succeed())
		})
	})
})
