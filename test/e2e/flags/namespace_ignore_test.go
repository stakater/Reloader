package flags

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/stakater/Reloader/test/e2e/utils"
)

var _ = Describe("Namespace Ignore Flag Tests", Serial, func() {
	var (
		deploymentName   string
		configMapName    string
		ignoredNamespace string
		watchedNamespace string
		adapter          *utils.DeploymentAdapter
	)

	BeforeEach(func() {
		deploymentName = utils.RandName("deploy")
		configMapName = utils.RandName("cm")
		adapter = utils.NewDeploymentAdapter(kubeClient)
	})

	AfterEach(func() {
		_ = utils.DeleteDeployment(ctx, kubeClient, ignoredNamespace, deploymentName)
		_ = utils.DeleteDeployment(ctx, kubeClient, watchedNamespace, deploymentName)
		_ = utils.DeleteConfigMap(ctx, kubeClient, ignoredNamespace, configMapName)
		_ = utils.DeleteConfigMap(ctx, kubeClient, watchedNamespace, configMapName)
	})

	Context("with ignoreNamespaces flag", Ordered, ContinueOnFailure, func() {
		BeforeAll(func() {
			// One Reloader per Context: its flags name these namespaces.
			ignoredNamespace = "ignored-" + utils.RandName("ns")
			watchedNamespace = "watched-" + utils.RandName("ns")
			err := utils.CreateNamespace(ctx, kubeClient, ignoredNamespace)
			Expect(err).NotTo(HaveOccurred())
			err = utils.CreateNamespace(ctx, kubeClient, watchedNamespace)
			Expect(err).NotTo(HaveOccurred())

			err = deployReloaderWithFlags(map[string]string{
				"reloader.ignoreNamespaces": ignoredNamespace,
			})
			Expect(err).NotTo(HaveOccurred())

			err = waitForReloaderReady()
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			_ = undeployReloader()
			_ = utils.DeleteNamespace(ctx, kubeClient, ignoredNamespace)
			_ = utils.DeleteNamespace(ctx, kubeClient, watchedNamespace)
		})

		It("should NOT reload in ignored namespace", func() {
			By("Creating a ConfigMap in the ignored namespace")
			_, err := utils.CreateConfigMap(ctx, kubeClient, ignoredNamespace, configMapName,
				map[string]string{"key": "initial"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Creating a Deployment in the ignored namespace")
			_, err = utils.CreateDeployment(ctx, kubeClient, ignoredNamespace, deploymentName,
				utils.WithConfigMapEnvFrom(configMapName),
				utils.WithAnnotations(utils.BuildConfigMapReloadAnnotation(configMapName)),
			)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Deployment to be ready")
			err = adapter.WaitReady(ctx, ignoredNamespace, deploymentName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())

			By("Updating the ConfigMap")
			control, triggerControl := utils.NewControlPair(ctx, kubeClient, watchedNamespace, utils.ControlConfigMap, nil)
			target := utils.MustReloadProbe(ctx, adapter, ignoredNamespace, deploymentName)
			err = utils.UpdateConfigMap(ctx, kubeClient, ignoredNamespace, configMapName, map[string]string{"key": "updated"})
			Expect(err).NotTo(HaveOccurred())

			By("Verifying Deployment was NOT reloaded (ignored namespace)")
			triggerControl()
			utils.ExpectNotReloaded(ctx, target, control)
		})

		It("should reload in watched (non-ignored) namespace", func() {
			By("Creating a ConfigMap in the watched namespace")
			_, err := utils.CreateConfigMap(ctx, kubeClient, watchedNamespace, configMapName,
				map[string]string{"key": "initial"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Creating a Deployment in the watched namespace")
			_, err = utils.CreateDeployment(ctx, kubeClient, watchedNamespace, deploymentName,
				utils.WithConfigMapEnvFrom(configMapName),
				utils.WithAnnotations(utils.BuildConfigMapReloadAnnotation(configMapName)),
			)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Deployment to be ready")
			err = adapter.WaitReady(ctx, watchedNamespace, deploymentName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())

			By("Updating the ConfigMap")
			// Capture the reload-annotation baseline before the trigger to avoid the
			// TOCTOU race where Reloader reloads before WaitReloaded records its baseline.
			priorReload, err := adapter.GetPodTemplateAnnotation(ctx, watchedNamespace, deploymentName, utils.AnnotationLastReloadedFrom)
			Expect(err).NotTo(HaveOccurred())
			err = utils.UpdateConfigMap(ctx, kubeClient, watchedNamespace, configMapName, map[string]string{"key": "updated"})
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Deployment to be reloaded")
			reloaded, err := adapter.WaitReloadedFrom(ctx, watchedNamespace, deploymentName,
				utils.AnnotationLastReloadedFrom, priorReload, utils.ReloadTimeout)
			Expect(err).NotTo(HaveOccurred())
			Expect(reloaded).To(BeTrue(), "Deployment in non-ignored namespace should be reloaded")
		})
	})
})
