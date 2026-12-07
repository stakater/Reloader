package flags

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/stakater/Reloader/test/e2e/utils"
)

var _ = Describe("Reload On Create Flag Tests", Serial, func() {
	var (
		deploymentName  string
		configMapName   string
		createNamespace string
		adapter         *utils.DeploymentAdapter
	)

	BeforeEach(func() {
		deploymentName = utils.RandName("deploy")
		configMapName = utils.RandName("cm")
		adapter = utils.NewDeploymentAdapter(kubeClient)
	})

	AfterEach(func() {
		_ = utils.DeleteDeployment(ctx, kubeClient, createNamespace, deploymentName)
		_ = utils.DeleteConfigMap(ctx, kubeClient, createNamespace, configMapName)
	})

	Context("with reloadOnCreate=true flag", Ordered, ContinueOnFailure, func() {
		BeforeAll(func() {
			// One Reloader per Context: its flags name these namespaces.
			createNamespace = "create-" + utils.RandName("ns")
			err := utils.CreateNamespace(ctx, kubeClient, createNamespace)
			Expect(err).NotTo(HaveOccurred())

			err = deployReloaderWithFlags(map[string]string{
				"reloader.reloadOnCreate": "true",
			})
			Expect(err).NotTo(HaveOccurred())

			err = waitForReloaderReady()
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			_ = undeployReloader()
			_ = utils.DeleteNamespace(ctx, kubeClient, createNamespace)
		})

		It("should reload when a new ConfigMap is created", func() {
			By("Creating a Deployment with annotation for a ConfigMap that doesn't exist yet")
			_, err := utils.CreateDeployment(ctx, kubeClient, createNamespace, deploymentName,
				utils.WithAnnotations(utils.BuildConfigMapReloadAnnotation(configMapName)),
			)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Deployment to be ready")
			err = adapter.WaitReady(ctx, createNamespace, deploymentName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())

			By("Creating the ConfigMap that the Deployment references")
			// Capture the reload-annotation baseline before the trigger to avoid the
			// TOCTOU race where Reloader reloads before WaitReloaded records its baseline.
			priorReload, err := adapter.GetPodTemplateAnnotation(ctx, createNamespace, deploymentName, utils.AnnotationLastReloadedFrom)
			Expect(err).NotTo(HaveOccurred())
			_, err = utils.CreateConfigMap(ctx, kubeClient, createNamespace, configMapName,
				map[string]string{"key": "value"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Deployment to be reloaded (reloadOnCreate=true)")
			reloaded, err := adapter.WaitReloadedFrom(ctx, createNamespace, deploymentName,
				utils.AnnotationLastReloadedFrom, priorReload, utils.ReloadTimeout)
			Expect(err).NotTo(HaveOccurred())
			Expect(reloaded).To(BeTrue(), "Deployment should reload when referenced ConfigMap is created")
		})

		It("should reload when a new Secret is created", func() {
			secretName := utils.RandName("secret")
			defer func() { _ = utils.DeleteSecret(ctx, kubeClient, createNamespace, secretName) }()

			By("Creating a Deployment with annotation for a Secret that doesn't exist yet")
			_, err := utils.CreateDeployment(ctx, kubeClient, createNamespace, deploymentName,
				utils.WithAnnotations(utils.BuildSecretReloadAnnotation(secretName)),
			)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Deployment to be ready")
			err = adapter.WaitReady(ctx, createNamespace, deploymentName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())

			By("Creating the Secret that the Deployment references")
			// Capture the reload-annotation baseline before the trigger to avoid the
			// TOCTOU race where Reloader reloads before WaitReloaded records its baseline.
			priorReload, err := adapter.GetPodTemplateAnnotation(ctx, createNamespace, deploymentName, utils.AnnotationLastReloadedFrom)
			Expect(err).NotTo(HaveOccurred())
			_, err = utils.CreateSecretFromStrings(ctx, kubeClient, createNamespace, secretName,
				map[string]string{"password": "secret"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Deployment to be reloaded (reloadOnCreate=true)")
			reloaded, err := adapter.WaitReloadedFrom(ctx, createNamespace, deploymentName,
				utils.AnnotationLastReloadedFrom, priorReload, utils.ReloadTimeout)
			Expect(err).NotTo(HaveOccurred())
			Expect(reloaded).To(BeTrue(), "Deployment should reload when referenced Secret is created")
		})
	})

	Context("with reloadOnCreate=false (default)", Ordered, ContinueOnFailure, func() {
		BeforeAll(func() {
			// One Reloader per Context: its flags name these namespaces.
			createNamespace = "create-" + utils.RandName("ns")
			err := utils.CreateNamespace(ctx, kubeClient, createNamespace)
			Expect(err).NotTo(HaveOccurred())

			err = deployReloaderWithFlags(map[string]string{})
			Expect(err).NotTo(HaveOccurred())

			err = waitForReloaderReady()
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			_ = undeployReloader()
			_ = utils.DeleteNamespace(ctx, kubeClient, createNamespace)
		})

		It("should NOT reload when a new ConfigMap is created (default behavior)", func() {
			By("Creating a Deployment with annotation for a ConfigMap that doesn't exist yet")
			_, err := utils.CreateDeployment(ctx, kubeClient, createNamespace, deploymentName,
				utils.WithAnnotations(utils.BuildConfigMapReloadAnnotation(configMapName)),
			)
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Deployment to be ready")
			err = adapter.WaitReady(ctx, createNamespace, deploymentName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())

			By("Creating the ConfigMap that the Deployment references")
			control, triggerControl := utils.NewControlPair(ctx, kubeClient, createNamespace, utils.ControlConfigMap, nil)
			target := utils.MustReloadProbe(ctx, adapter, createNamespace, deploymentName)
			_, err = utils.CreateConfigMap(ctx, kubeClient, createNamespace, configMapName,
				map[string]string{"key": "value"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Verifying Deployment was NOT reloaded (reloadOnCreate=false)")
			triggerControl()
			utils.ExpectNotReloaded(ctx, target, control)
		})
	})
})
