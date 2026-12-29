package app

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// envFile returns the settings of an env file, by name, without the comments.
func envFile(content string) map[string]string {
	settings := map[string]string{}
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, _ := strings.Cut(line, "=")
		settings[name] = value
	}
	return settings
}

// k8sContainer is the part of a container of the manifests the tests read.
type k8sContainer struct {
	Name  string
	Image string
	Args  []string
	Ports []struct {
		Name          string
		ContainerPort int `yaml:"containerPort"`
	}
	EnvFrom []struct {
		ConfigMapRef *struct{ Name string } `yaml:"configMapRef"`
		SecretRef    *struct{ Name string } `yaml:"secretRef"`
	} `yaml:"envFrom"`
	StartupProbe   *k8sProbe `yaml:"startupProbe"`
	LivenessProbe  *k8sProbe `yaml:"livenessProbe"`
	ReadinessProbe *k8sProbe `yaml:"readinessProbe"`
	Resources      struct {
		Limits map[string]string
	}
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
		ReadOnlyRootFilesystem   bool  `yaml:"readOnlyRootFilesystem"`
		Capabilities             struct{ Drop []string }
	} `yaml:"securityContext"`
}

type k8sProbe struct {
	HTTPGet struct {
		Path string
		Port string
	} `yaml:"httpGet"`
}

// k8sPod is the part of the pod template the tests read.
type k8sPod struct {
	Metadata struct{ Labels map[string]string }
	Spec     struct {
		TerminationGracePeriodSeconds int    `yaml:"terminationGracePeriodSeconds"`
		AutomountServiceAccountToken  bool   `yaml:"automountServiceAccountToken"`
		RestartPolicy                 string `yaml:"restartPolicy"`
		SecurityContext               struct {
			RunAsNonRoot bool `yaml:"runAsNonRoot"`
			RunAsUser    int  `yaml:"runAsUser"`
		} `yaml:"securityContext"`
		Containers []k8sContainer
	}
}

type k8sKustomization struct {
	Labels []struct {
		Pairs map[string]string
	}
	Resources          []string
	ConfigMapGenerator []struct {
		Name string
		Envs []string
	} `yaml:"configMapGenerator"`
	SecretGenerator []struct {
		Name string
		Envs []string
	} `yaml:"secretGenerator"`
	Images []struct {
		Name   string
		NewTag string `yaml:"newTag"`
	}
}

func (suite *generatorsTestSuite) yaml(file string, into any) {
	suite.Require().NoError(yaml.Unmarshal([]byte(suite.read(file)), into), file)
}

// k8sManifests creates deploy/k8s, and checks that it is consistent: the
// settings of .env, the ports, the probes, the names of the generated
// ConfigMap and Secrets and of the images. It returns the settings of
// config.env.
func (suite *generatorsTestSuite) k8sManifests() map[string]string {
	suite.Require().NoError(os.RemoveAll(filepath.Join(suite.cli.RootPath, "deploy")))
	_ = os.Remove(filepath.Join(suite.cli.RootPath, ".env"))
	suite.Require().NoError(suite.cli.createDotEnvFile("github.com/acme/shop", "shop"))
	suite.Require().NoError(suite.cli.createK8sFiles("github.com/acme/shop", "shop"))

	for file := range k8sFiles {
		suite.NotContains(suite.read("deploy/k8s/"+file), "<no value>", file)
	}

	// every setting of .env is in config.env or secrets.env, once; the
	// migrations have theirs alone
	dotEnv := envFile(suite.read(".env"))
	config := envFile(suite.read("deploy/k8s/config.env"))
	secrets := envFile(suite.read("deploy/k8s/secrets.env.example"))
	migrateSecrets := envFile(suite.read("deploy/k8s/migrate/secrets.env.example"))
	var want, got []string
	for name := range dotEnv {
		if name != "DATABASE_MIGRATE_URL" {
			want = append(want, name)
		}
	}
	for name := range config {
		got = append(got, name)
		suite.NotContains(secrets, name, "%s in config.env and in secrets.env", name)
	}
	for name := range secrets {
		got = append(got, name)
	}
	suite.ElementsMatch(want, got, "the settings of .env")
	suite.Equal([]string{"DATABASE_MIGRATE_URL"}, slices.Collect(maps.Keys(migrateSecrets)))
	suite.Contains(migrateSecrets["DATABASE_MIGRATE_URL"], "/shop?sslmode=require")
	for _, name := range []string{"DATABASE_PASS", "REDIS_PASSWORD", "SMTP_PASSWORD"} {
		suite.Contains(secrets, name, "a password, in the Secret")
		suite.Empty(secrets[name], "no password in git")
	}
	suite.Contains(suite.read("deploy/k8s/secrets.env.example"), "\n# HTTP_CLIENT_BILLING_TOKEN=\n", "the tokens of the HTTP clients, in the Secret")
	suite.Contains(suite.read("deploy/k8s/config.env"), "their _TOKEN in secrets.env\nHTTP_CLIENT_SERVICES=\n")

	// production
	suite.Equal("false", config["DEBUG_MODE"])
	suite.Equal("json", config["LOG_FORMAT"])
	suite.Equal("true", config["COOKIE_SECURE"])
	suite.Equal("require", config["DATABASE_SSL_MODE"])
	suite.Equal("github.com/acme/shop", config["APP_NAME"])
	suite.NotEmpty(config["SMTP_HOST"], "required with DEBUG_MODE=false")
	delay, err := time.ParseDuration(config["APP_SHUTDOWN_DELAY"])
	suite.Require().NoError(err)
	timeout, err := time.ParseDuration(config["APP_SHUTDOWN_TIMEOUT"])
	suite.Require().NoError(err)
	suite.Positive(delay, "the Service stops sending requests during the drain")

	var kustomization k8sKustomization
	suite.yaml("deploy/k8s/kustomization.yaml", &kustomization)
	suite.Equal([]string{"deployment.yaml", "service.yaml", "pdb.yaml"}, kustomization.Resources)
	suite.Require().Len(kustomization.Labels, 1)
	suite.Equal(map[string]string{"app.kubernetes.io/part-of": "shop"}, kustomization.Labels[0].Pairs, "the label of make k8s-delete")
	suite.Require().Len(kustomization.ConfigMapGenerator, 1)
	suite.Equal("shop-config", kustomization.ConfigMapGenerator[0].Name)
	suite.Equal([]string{"config.env"}, kustomization.ConfigMapGenerator[0].Envs)
	suite.Require().Len(kustomization.SecretGenerator, 1)
	suite.Equal("shop-secrets", kustomization.SecretGenerator[0].Name)
	suite.Equal([]string{"secrets.env"}, kustomization.SecretGenerator[0].Envs)
	suite.Require().Len(kustomization.Images, 1)

	var deployment struct {
		Kind     string
		Metadata struct{ Name string }
		Spec     struct {
			Replicas int
			Selector struct {
				MatchLabels map[string]string `yaml:"matchLabels"`
			}
			Template k8sPod
		}
	}
	suite.yaml("deploy/k8s/deployment.yaml", &deployment)
	suite.Equal("Deployment", deployment.Kind)
	suite.Equal("shop", deployment.Metadata.Name)
	suite.GreaterOrEqual(deployment.Spec.Replicas, 2, "the PodDisruptionBudget keeps one")
	pod := deployment.Spec.Template
	suite.Equal(deployment.Spec.Selector.MatchLabels, pod.Metadata.Labels)
	suite.Greater(time.Duration(pod.Spec.TerminationGracePeriodSeconds)*time.Second, delay+timeout,
		"the pod is killed after the drain and the shutdown")
	suite.False(pod.Spec.AutomountServiceAccountToken, "the app does not call the API of the cluster")
	suite.True(pod.Spec.SecurityContext.RunAsNonRoot)
	suite.Equal(65532, pod.Spec.SecurityContext.RunAsUser, "the nonroot user of the distroless image")
	suite.Require().Len(pod.Spec.Containers, 1)
	app := pod.Spec.Containers[0]
	suite.Equal(kustomization.Images[0].Name, app.Image, "the image make k8s-deploy sets")
	suite.Equal("shop", app.Image)
	ports := map[string]int{}
	for _, port := range app.Ports {
		ports[port.Name] = port.ContainerPort
	}
	suite.Equal(config["HTTP_SERVER_PORT"], strconv.Itoa(ports["http"]), "the port of the app")
	for probe, path := range map[*k8sProbe]string{app.StartupProbe: "/livez", app.LivenessProbe: "/livez", app.ReadinessProbe: "/readyz"} {
		suite.Require().NotNil(probe)
		suite.Equal(path, probe.HTTPGet.Path)
		suite.Equal("http", probe.HTTPGet.Port)
	}
	suite.Require().Len(app.EnvFrom, 2)
	suite.Equal("shop-config", app.EnvFrom[0].ConfigMapRef.Name)
	suite.Equal("shop-secrets", app.EnvFrom[1].SecretRef.Name)
	suite.NotEmpty(app.Resources.Limits["memory"], "the limit of GOMEMLIMIT")
	suite.assertHardened(app)

	var service struct {
		Spec struct {
			Selector map[string]string
			Ports    []struct {
				Name       string
				TargetPort string `yaml:"targetPort"`
			}
		}
	}
	suite.yaml("deploy/k8s/service.yaml", &service)
	suite.Equal(pod.Metadata.Labels, service.Spec.Selector, "the pods of the Deployment")
	for _, port := range service.Spec.Ports {
		suite.Contains(ports, port.TargetPort, "a port of the container")
	}
	var pdb struct {
		Spec struct {
			Selector struct {
				MatchLabels map[string]string `yaml:"matchLabels"`
			}
		}
	}
	suite.yaml("deploy/k8s/pdb.yaml", &pdb)
	suite.Equal(pod.Metadata.Labels, pdb.Spec.Selector.MatchLabels)

	var migrateKustomization k8sKustomization
	suite.yaml("deploy/k8s/migrate/kustomization.yaml", &migrateKustomization)
	suite.Equal([]string{"job.yaml"}, migrateKustomization.Resources)
	suite.Equal(kustomization.Labels, migrateKustomization.Labels)
	suite.Empty(migrateKustomization.ConfigMapGenerator)
	suite.Require().Len(migrateKustomization.SecretGenerator, 1)
	suite.Equal("shop-migrate", migrateKustomization.SecretGenerator[0].Name)
	suite.Require().Len(migrateKustomization.Images, 1)
	var job struct {
		Kind     string
		Metadata struct{ Name string }
		Spec     struct {
			BackoffLimit          *int `yaml:"backoffLimit"`
			ActiveDeadlineSeconds int  `yaml:"activeDeadlineSeconds"`
			Template              k8sPod
		}
	}
	suite.yaml("deploy/k8s/migrate/job.yaml", &job)
	suite.Equal("Job", job.Kind)
	suite.Equal("shop-migrate", job.Metadata.Name, "the Job make k8s-migrate waits for")
	suite.Require().NotNil(job.Spec.BackoffLimit)
	suite.Zero(*job.Spec.BackoffLimit, "a failed migration leaves the database dirty")
	suite.Positive(job.Spec.ActiveDeadlineSeconds, "a Job that cannot start fails")
	suite.Equal("Never", job.Spec.Template.Spec.RestartPolicy)
	suite.True(job.Spec.Template.Spec.SecurityContext.RunAsNonRoot)
	suite.Equal(65534, job.Spec.Template.Spec.SecurityContext.RunAsUser, "nobody, the user of the image")
	suite.Require().Len(job.Spec.Template.Spec.Containers, 1)
	migrate := job.Spec.Template.Spec.Containers[0]
	suite.Equal(migrateKustomization.Images[0].Name, migrate.Image)
	suite.Equal("shop-migrate", migrate.Image)
	suite.Equal([]string{"up"}, migrate.Args)
	suite.Require().Len(migrate.EnvFrom, 1)
	suite.Equal("shop-migrate", migrate.EnvFrom[0].SecretRef.Name, "the URL of the migrations alone")
	suite.assertHardened(migrate)

	return config
}

func (suite *generatorsTestSuite) assertHardened(c k8sContainer) {
	suite.Require().NotNil(c.SecurityContext.AllowPrivilegeEscalation, c.Name)
	suite.False(*c.SecurityContext.AllowPrivilegeEscalation, c.Name)
	suite.True(c.SecurityContext.ReadOnlyRootFilesystem, c.Name)
	suite.Equal([]string{"ALL"}, c.SecurityContext.Capabilities.Drop, c.Name)
}

// The manifests of the basic project: the HTTP port alone, no broker.
func (suite *generatorsTestSuite) Test_GivenABasicProject_WhenTheManifestsAreCreated_ThenTheyAreConsistent() {
	config := suite.k8sManifests()

	suite.NotContains(config, "GRPC_SERVER_PORT")
	suite.NotContains(config, "OTEL_SERVICE_NAME")
	suite.NotContains(envFile(suite.read("deploy/k8s/secrets.env.example")), "RABBITMQ_URL")
	suite.NotContains(suite.read("deploy/k8s/deployment.yaml"), "grpc")
	suite.NotContains(suite.read("deploy/k8s/service.yaml"), "grpc")
}

// With gRPC, messaging, tracing and metrics, their settings and the gRPC
// port, on the container and on the Service.
func (suite *generatorsTestSuite) Test_GivenAProjectWithEverything_WhenTheManifestsAreCreated_ThenTheyAreConsistent() {
	suite.cli.grpc, suite.cli.messaging, suite.cli.tracing, suite.cli.metrics = new(true), new(true), new(true), new(true)
	config := suite.k8sManifests()

	suite.Equal("50051", config["GRPC_SERVER_PORT"])
	suite.Contains(suite.read("deploy/k8s/deployment.yaml"), "- name: grpc\n              containerPort: 50051\n")
	suite.Contains(suite.read("deploy/k8s/service.yaml"), "- name: grpc\n      port: 50051\n      targetPort: grpc\n")
	suite.Equal("http://otel-collector:4317", config["OTEL_EXPORTER_OTLP_ENDPOINT"])
	suite.Equal("http://otel-collector:4318/v1/metrics", config["OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"])
	suite.Contains(envFile(suite.read("deploy/k8s/secrets.env.example")), "RABBITMQ_URL", "its URL has the password")
}

// make k8s-deploy runs the migrations first and waits for them; the
// passwords of deploy/k8s are out of git and of the images.
func (suite *generatorsTestSuite) Test_GivenANewProject_WhenTheRootFilesAreCreated_ThenTheyDeployOnKubernetes() {
	suite.Require().NoError(suite.cli.createMakefileFile("github.com/acme/shop", "shop", false))
	suite.Require().NoError(suite.cli.createGitignoreFile())
	suite.Require().NoError(suite.cli.createDockerFiles("shop"))

	makefile := suite.read("Makefile")
	for _, part := range []string{
		"\n.PHONY: k8s-migrate k8s-deploy k8s-delete\n",
		"\tkubectl delete job shop-migrate --ignore-not-found --wait\n",
		"\tkubectl apply -k tmp/k8s/migrate\n",
		"*Failed*) kubectl logs job/shop-migrate; echo \"the migrations failed\"; exit 1;;",
		"\nk8s-deploy: k8s-migrate\n",
		"newName: $(IMAGE)\\n    newTag: $(VERSION)",
		"newName: $(IMAGE)-migrate\\n    newTag: $(VERSION)",
		"\tkubectl rollout status deployment/shop --timeout=$(K8S_TIMEOUT)\n",
		"\tkubectl delete deployment,service,poddisruptionbudget,job,configmap,secret -l app.kubernetes.io/part-of=shop\n",
	} {
		suite.Contains(makefile, part)
	}
	gitignore := strings.Split(suite.read(".gitignore"), "\n")
	suite.Contains(gitignore, "deploy/k8s/secrets.env")
	suite.Contains(gitignore, "deploy/k8s/migrate/secrets.env")
	suite.Contains(strings.Split(suite.read(".dockerignore"), "\n"), "deploy/", "the passwords out of the images")
}
