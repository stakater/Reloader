package argo

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/stakater/Reloader/test/e2e/utils"
)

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

		It("should restart a Rollout that uses workloadRef without a new revision", func() {
			DeferCleanup(func() {
				_ = utils.DeleteDeployment(ctx, kubeClient, testNamespace, rolloutName)
			})

			By("Creating a ConfigMap")
			_, err := utils.CreateConfigMap(ctx, kubeClient, testNamespace, configMapName,
				map[string]string{"key": "initial"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Creating a Deployment and an Argo Rollout that references it")
			_, err = utils.CreateDeployment(ctx, kubeClient, testNamespace, rolloutName,
				utils.WithReplicas(0),
				utils.WithConfigMapEnvFrom(configMapName),
			)
			Expect(err).NotTo(HaveOccurred())
			_, err = utils.CreateRollout(ctx, rolloutsClient, testNamespace, rolloutName,
				utils.WithRolloutWorkloadRef(rolloutName),
				utils.WithRolloutAnnotations(utils.BuildAutoTrueAnnotation()),
				utils.WithRolloutObjectAnnotations(utils.BuildRolloutRestartStrategyAnnotation()),
			)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Rollout to be ready")
			err = adapter.WaitReady(ctx, testNamespace, rolloutName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())
			before, err := rolloutsClient.ArgoprojV1alpha1().Rollouts(testNamespace).Get(ctx, rolloutName, metav1.GetOptions{})
			Expect(err).NotTo(HaveOccurred())
			podUIDs := func(g Gomega) []types.UID {
				pods, err := kubeClient.CoreV1().Pods(testNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + rolloutName})
				g.Expect(err).NotTo(HaveOccurred())
				uids := make([]types.UID, 0, len(pods.Items))
				for i := range pods.Items {
					uids = append(uids, pods.Items[i].UID)
				}
				return uids
			}
			oldPods, err := kubeClient.CoreV1().Pods(testNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + rolloutName})
			Expect(err).NotTo(HaveOccurred())
			Expect(oldPods.Items).To(HaveLen(1))
			oldPodUID := oldPods.Items[0].UID
			// Argo Rollouts skips pods whose CreationTimestamp equals spec.restartAt (1s precision).
			if wait := time.Until(oldPods.Items[0].CreationTimestamp.Add(2 * time.Second)); wait > 0 {
				time.Sleep(wait)
			}

			By("Updating the ConfigMap")
			err = utils.UpdateConfigMap(ctx, kubeClient, testNamespace, configMapName, map[string]string{"key": "updated"})
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for the pod to be replaced")
			Eventually(podUIDs, utils.WorkloadReadyTimeout, "1s").Should(And(HaveLen(1), Not(ContainElement(oldPodUID))))

			By("Checking that no new revision was created")
			after, err := rolloutsClient.ArgoprojV1alpha1().Rollouts(testNamespace).Get(ctx, rolloutName, metav1.GetOptions{})
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Spec.RestartAt).NotTo(BeNil())
			Expect(after.Status.CurrentPodHash).To(Equal(before.Status.CurrentPodHash))
			Expect(after.Annotations).To(HaveKey(utils.AnnotationLastReloadedFrom))
		})
	})
})
