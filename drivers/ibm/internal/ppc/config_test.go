package ppc

import (
	"context"
	"errors"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/konflux-ci/may/api/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

var _ = Describe("Config", func() {
	var secret corev1.Secret
	var namespace corev1.Namespace

	BeforeEach(func(ctx context.Context) {
		namespace = corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "may-system-",
			},
		}
		Expect(k8sClient.Create(ctx, &namespace)).To(Succeed())

		secret = corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "may-ibm-apikey",
				Namespace: namespace.Name,
			},
			Data: map[string][]byte{
				ApiKeySecretKey: []byte("not-a-secret-value"),
			},
		}
		Expect(k8sClient.Create(ctx, &secret)).To(Succeed())
	})

	AfterEach(func(ctx context.Context) {
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Delete(ctx, &namespace)).To(Succeed())
		}).WithTimeout(1 * time.Minute).WithContext(ctx).To(Succeed())

		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Delete(ctx, &secret)).To(Succeed())
		}).WithTimeout(1 * time.Minute).WithContext(ctx).To(Succeed())
	})

	Context("getAPIKeyFromSecret", func() {
		It("propagates any APIServer error while getting Secret", func(ctx context.Context) {
			By("getting APIKey from secret")
			expectedErr := errors.New("error")
			apiKey, err := getAPIKeyFromSecret(ctx,
				interceptor.NewClient(k8sClient, interceptor.Funcs{
					Get: func(ctx context.Context, client client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						return expectedErr
					},
				}),
				v1alpha1.HostCoreSpec{
					CloudProviderData: map[string]string{
						CloudProviderDataApiKeySecret: "not-existing",
					},
				}, namespace.Name)

			By("checking the expected error was returned")
			Expect(err).To(MatchError(expectedErr))
			Expect(apiKey).To(BeEmpty())
		})

		It("return empty string if no secret reference in the Host", func(ctx context.Context) {
			By("getting APIKey from secret")
			apiKey, err := getAPIKeyFromSecret(ctx, k8sClient, v1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{},
			}, namespace.Name)

			By("checking an error was not returned")
			Expect(err).NotTo(HaveOccurred())
			Expect(apiKey).To(BeEmpty())
		})

		It("retrieves the APIKey from Secret", func(ctx context.Context) {
			By("getting APIKey from secret")
			apiKey, err := getAPIKeyFromSecret(ctx, k8sClient, v1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{
					CloudProviderDataApiKeySecret: secret.Name,
				},
			}, secret.Namespace)

			By("checking the returned APIKey")
			Expect(apiKey).To(Equal(string(secret.Data[ApiKeySecretKey])))
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Context("readIBMPIOptions", func() {
		It("propagates kubernetes' Secret NotFound error", func(ctx context.Context) {
			By("reading IBMOptions from Secret")
			o, err := readIBMPIOptions(ctx, k8sClient, v1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{
					CloudProviderDataApiKeySecret: "not-existing",
				},
			}, namespace.Name)

			By("checking NotFound error was returned")
			Expect(o).To(BeNil())
			Expect(err).To(MatchError(kerrors.IsNotFound, "IsNotFound"))
		})

		It("builds the IBMPIOptions with Host's data", func(ctx context.Context) {
			By("reading IBMOptions from Secret")
			h := v1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{
					CloudProviderDataApiKeySecret: secret.Name,
					CloudProviderDataAccountId:    "account-id",
					CloudProviderDataZone:         "zone",
				},
			}
			o, err := readIBMPIOptions(ctx, k8sClient, h, secret.Namespace)

			By("checking obtained configuration")
			Expect(err).NotTo(HaveOccurred())
			Expect(o).NotTo(BeNil())
			Expect(o.UserAccount).To(Equal(h.CloudProviderData[CloudProviderDataAccountId]))
			Expect(o.Zone).To(Equal(h.CloudProviderData[CloudProviderDataZone]))
			Expect(o.Authenticator).NotTo(BeNil())
			a := o.Authenticator.(*core.IamAuthenticator)
			Expect(a.ApiKey).To(Equal(string(secret.Data[ApiKeySecretKey])))
		})
	})
})
