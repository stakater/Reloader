package flags

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/stakater/Reloader/test/e2e/utils"
)

var _ = Describe("Ignored Workloads Flag Tests", Serial, func() {
	var (
		cronJobName       string
		configMapName     string
		ignoreNS          string
		cronJobAdapter    *utils.CronJobAdapter
		deploymentAdapter *utils.DeploymentAdapter
	)

	BeforeEach(func() {
		cronJobName = utils.RandName("cj")
		configMapName = utils.RandName("cm")
		cronJobAdapter = utils.NewCronJobAdapter(kubeClient)
		deploymentAdapter = utils.NewDeploymentAdapter(kubeClient)
	})

	AfterEach(func() {
		_ = utils.DeleteCronJob(ctx, kubeClient, ignoreNS, cronJobName)
		_ = utils.DeleteConfigMap(ctx, kubeClient, ignoreNS, configMapName)
	})

	Context("with ignoreCronJobs=true flag", Ordered, ContinueOnFailure, func() {
		BeforeAll(func() {
			// One Reloader per Context: its flags name these namespaces.
			ignoreNS = "ignore-wl-" + utils.RandName("ns")
			err := utils.CreateNamespace(ctx, kubeClient, ignoreNS)
			Expect(err).NotTo(HaveOccurred())

			err = deployReloaderWithFlags(map[string]string{
				"reloader.ignoreCronJobs": "true",
			})
			Expect(err).NotTo(HaveOccurred())

			err = waitForReloaderReady()
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			_ = undeployReloader()
			_ = utils.DeleteNamespace(ctx, kubeClient, ignoreNS)
		})

		It("should NOT reload CronJobs when ignoreCronJobs=true", func() {
			By("Creating a ConfigMap")
			_, err := utils.CreateConfigMap(ctx, kubeClient, ignoreNS, configMapName,
				map[string]string{"key": "initial"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Creating a CronJob with auto annotation referencing the ConfigMap")
			_, err = utils.CreateCronJob(ctx, kubeClient, ignoreNS, cronJobName,
				utils.WithCronJobConfigMapEnvFrom(configMapName),
				utils.WithCronJobAnnotations(utils.BuildAutoTrueAnnotation()),
			)
			Expect(err).NotTo(HaveOccurred())

			Expect(cronJobAdapter.WaitReady(ctx, ignoreNS, cronJobName, utils.WorkloadReadyTimeout)).To(Succeed())

			By("Creating a control Deployment that the same change must reload")
			control := utils.NewControlDeployment(ctx, kubeClient, ignoreNS, utils.RandName("control"),
				utils.WithConfigMapEnvFrom(configMapName),
				utils.WithAnnotations(utils.BuildAutoTrueAnnotation()),
			)
			// A CronJob is reloaded by creating a Job from it; its fingerprint includes those Jobs.
			target := utils.MustReloadProbe(ctx, cronJobAdapter, ignoreNS, cronJobName)

			By("Updating the ConfigMap")
			err = utils.UpdateConfigMap(ctx, kubeClient, ignoreNS, configMapName, map[string]string{"key": "updated"})
			Expect(err).NotTo(HaveOccurred())

			By("Verifying the control reloaded and the CronJob did not start a Job (ignoreCronJobs=true)")
			utils.ExpectNotReloaded(ctx, target, control)
		})

		It("should still reload Deployments when ignoreCronJobs=true", func() {
			deploymentName := utils.RandName("deploy")

			By("Creating a ConfigMap")
			_, err := utils.CreateConfigMap(ctx, kubeClient, ignoreNS, configMapName,
				map[string]string{"key": "initial"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Creating a Deployment with auto annotation referencing the ConfigMap")
			_, err = utils.CreateDeployment(ctx, kubeClient, ignoreNS, deploymentName,
				utils.WithConfigMapEnvFrom(configMapName),
				utils.WithAnnotations(utils.BuildAutoTrueAnnotation()),
			)
			Expect(err).NotTo(HaveOccurred())
			defer func() {
				_ = utils.DeleteDeployment(ctx, kubeClient, ignoreNS, deploymentName)
			}()

			By("Waiting for Deployment to be ready")
			err = deploymentAdapter.WaitReady(ctx, ignoreNS, deploymentName, utils.WorkloadReadyTimeout)
			Expect(err).NotTo(HaveOccurred())

			By("Updating the ConfigMap")
			// Capture the reload-annotation baseline before the trigger to avoid the
			// TOCTOU race where Reloader reloads before WaitReloaded records its baseline.
			priorReload, err := deploymentAdapter.GetPodTemplateAnnotation(ctx, ignoreNS, deploymentName, utils.AnnotationLastReloadedFrom)
			Expect(err).NotTo(HaveOccurred())
			err = utils.UpdateConfigMap(ctx, kubeClient, ignoreNS, configMapName, map[string]string{"key": "updated-deploy"})
			Expect(err).NotTo(HaveOccurred())

			By("Waiting for Deployment to be reloaded (Deployment should still work)")
			reloaded, err := deploymentAdapter.WaitReloadedFrom(ctx, ignoreNS, deploymentName,
				utils.AnnotationLastReloadedFrom, priorReload, utils.ReloadTimeout)
			Expect(err).NotTo(HaveOccurred())
			Expect(reloaded).To(BeTrue(), "Deployment should still reload with ignoreCronJobs=true")
		})
	})

	Context("with both ignoreCronJobs=true and ignoreJobs=true flags", Ordered, ContinueOnFailure, func() {
		BeforeAll(func() {
			// One Reloader per Context: its flags name these namespaces.
			ignoreNS = "ignore-wl-" + utils.RandName("ns")
			err := utils.CreateNamespace(ctx, kubeClient, ignoreNS)
			Expect(err).NotTo(HaveOccurred())

			err = deployReloaderWithFlags(map[string]string{
				"reloader.ignoreCronJobs": "true",
				"reloader.ignoreJobs":     "true",
			})
			Expect(err).NotTo(HaveOccurred())

			err = waitForReloaderReady()
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			_ = undeployReloader()
			_ = utils.DeleteNamespace(ctx, kubeClient, ignoreNS)
		})

		It("should NOT reload CronJobs when both job flags are true", func() {
			By("Creating a ConfigMap")
			_, err := utils.CreateConfigMap(ctx, kubeClient, ignoreNS, configMapName,
				map[string]string{"key": "initial"}, nil)
			Expect(err).NotTo(HaveOccurred())

			By("Creating a CronJob with auto annotation")
			_, err = utils.CreateCronJob(ctx, kubeClient, ignoreNS, cronJobName,
				utils.WithCronJobConfigMapEnvFrom(configMapName),
				utils.WithCronJobAnnotations(utils.BuildAutoTrueAnnotation()),
			)
			Expect(err).NotTo(HaveOccurred())

			Expect(cronJobAdapter.WaitReady(ctx, ignoreNS, cronJobName, utils.WorkloadReadyTimeout)).To(Succeed())

			By("Creating a control Deployment that the same change must reload")
			control := utils.NewControlDeployment(ctx, kubeClient, ignoreNS, utils.RandName("control"),
				utils.WithConfigMapEnvFrom(configMapName),
				utils.WithAnnotations(utils.BuildAutoTrueAnnotation()),
			)
			// A CronJob is reloaded by creating a Job from it; its fingerprint includes those Jobs.
			target := utils.MustReloadProbe(ctx, cronJobAdapter, ignoreNS, cronJobName)

			By("Updating the ConfigMap")
			err = utils.UpdateConfigMap(ctx, kubeClient, ignoreNS, configMapName, map[string]string{"key": "updated"})
			Expect(err).NotTo(HaveOccurred())

			By("Verifying the control reloaded and the CronJob did not start a Job")
			utils.ExpectNotReloaded(ctx, target, control)
		})
	})
})
