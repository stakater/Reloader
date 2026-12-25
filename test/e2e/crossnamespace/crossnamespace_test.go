package crossnamespace

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/stakater/Reloader/test/e2e/utils"
)

var _ = Describe("Cross-Namespace Reload Tests", func() {
	var (
		deploymentName string
		sourceName     string
		sourceNS       string
		adapter        *utils.DeploymentAdapter
	)

	BeforeEach(func() {
		deploymentName = utils.RandName("deploy")
		sourceName = utils.RandName("source")
		sourceNS = "source-" + utils.RandName("ns")
		adapter = utils.NewDeploymentAdapter(kubeClient)
		Expect(utils.CreateNamespace(ctx, kubeClient, sourceNS)).To(Succeed())
	})

	AfterEach(func() {
		_ = utils.DeleteDeployment(ctx, kubeClient, testNamespace, deploymentName)
		_ = utils.DeleteNamespace(ctx, kubeClient, sourceNS)
	})

	createConfigMap := func(annotations map[string]string) {
		GinkgoHelper()
		_, err := utils.CreateConfigMap(ctx, kubeClient, sourceNS, sourceName,
			map[string]string{"key": "initial"}, annotations)
		Expect(err).NotTo(HaveOccurred())
	}

	updateConfigMap := func() error {
		return utils.UpdateConfigMap(ctx, kubeClient, sourceNS, sourceName, map[string]string{"key": "updated"})
	}

	// deployAndUpdate deploys a workload with the given annotations in testNamespace and
	// updates the source. It returns the reload annotation from before the update, so
	// that a fast reload is not missed.
	deployAndUpdate := func(workloadAnnotations map[string]string, updateSource func() error) string {
		GinkgoHelper()
		_, err := utils.CreateDeployment(ctx, kubeClient, testNamespace, deploymentName,
			utils.WithAnnotations(workloadAnnotations))
		Expect(err).NotTo(HaveOccurred())
		Expect(adapter.WaitReady(ctx, testNamespace, deploymentName, utils.WorkloadReadyTimeout)).To(Succeed())

		prior, err := adapter.GetPodTemplateAnnotation(ctx, testNamespace, deploymentName, utils.AnnotationLastReloadedFrom)
		Expect(err).NotTo(HaveOccurred())
		Expect(updateSource()).To(Succeed())
		return prior
	}

	expectReloaded := func(prior string) {
		GinkgoHelper()
		reloaded, err := adapter.WaitReloadedFrom(ctx, testNamespace, deploymentName,
			utils.AnnotationLastReloadedFrom, prior, utils.ReloadTimeout)
		Expect(err).NotTo(HaveOccurred())
		Expect(reloaded).To(BeTrue(), "Deployment should reload")
	}

	expectNotReloaded := func(prior string) {
		GinkgoHelper()
		time.Sleep(utils.NegativeTestWait)
		reloaded, err := adapter.WaitReloadedFrom(ctx, testNamespace, deploymentName,
			utils.AnnotationLastReloadedFrom, prior, utils.ShortTimeout)
		Expect(err).NotTo(HaveOccurred())
		Expect(reloaded).To(BeFalse(), "Deployment should NOT reload")
	}

	It("should reload when the ConfigMap allows the workload's namespace", func() {
		createConfigMap(utils.BuildAllowedNamespacesAnnotation(testNamespace))
		expectReloaded(deployAndUpdate(
			utils.BuildConfigMapReloadAnnotation(sourceNS+"/"+sourceName), updateConfigMap))
	})

	It("should reload when the Secret allows the workload's namespace", func() {
		_, err := utils.CreateSecretFromStrings(ctx, kubeClient, sourceNS, sourceName,
			map[string]string{"password": "initial"}, utils.BuildAllowedNamespacesAnnotation(testNamespace))
		Expect(err).NotTo(HaveOccurred())
		expectReloaded(deployAndUpdate(
			utils.BuildSecretReloadAnnotation(sourceNS+"/"+sourceName),
			func() error {
				return utils.UpdateSecretFromStrings(ctx, kubeClient, sourceNS, sourceName,
					map[string]string{"password": "updated"})
			}))
	})

	It("should reload when the ConfigMap allows all namespaces", func() {
		createConfigMap(utils.BuildAllowedNamespacesAnnotation("*"))
		expectReloaded(deployAndUpdate(
			utils.BuildConfigMapReloadAnnotation(sourceNS+"/"+sourceName), updateConfigMap))
	})

	It("should NOT reload when the ConfigMap has not opted in", func() {
		createConfigMap(nil)
		expectNotReloaded(deployAndUpdate(
			utils.BuildConfigMapReloadAnnotation(sourceNS+"/"+sourceName), updateConfigMap))
	})

	It("should NOT reload when the ConfigMap only allows a different namespace", func() {
		createConfigMap(utils.BuildAllowedNamespacesAnnotation("some-other-namespace"))
		expectNotReloaded(deployAndUpdate(
			utils.BuildConfigMapReloadAnnotation(sourceNS+"/"+sourceName), updateConfigMap))
	})
})
