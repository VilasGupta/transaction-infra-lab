terraform {
  required_providers {
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "~> 2.0"
    }
  }
}

provider "kubernetes" {
  config_path    = "~/.kube/config"
  config_context = "kind-transaction-infra-lab"
}

resource "kubernetes_namespace" "app" {
  metadata {
    name = "transaction-infra-lab"
  }
}


resource "kubernetes_secret" "app" {
  metadata {
    name      = "transaction-infra-lab-secret"
    namespace = kubernetes_namespace.app.metadata[0].name
  }

  data = {
    DB_USER     = var.db_user
    DB_PASSWORD = var.db_password
  }
}

resource "kubernetes_config_map" "app" {
  metadata {
    name      = "transaction-infra-lab-config"
    namespace = kubernetes_namespace.app.metadata[0].name
  }

  data = {
    DB_HOST     = "mysql-service"
    DB_PORT     = "3306"
    DB_NAME     = var.db_name
    SERVER_PORT = "8080"
  }
}

resource "kubernetes_secret" "mysql" {
  metadata {
    name      = "mysql-secret"
    namespace = kubernetes_namespace.app.metadata[0].name
  }

  data = {
    MYSQL_ROOT_PASSWORD = var.db_password
  }
}

resource "kubernetes_service" "mysql" {
  metadata {
    name      = "mysql-service"
    namespace = kubernetes_namespace.app.metadata[0].name
  }

  spec {
    selector = {
      app = "mysql"
    }
    cluster_ip = "None"
    port {
      port        = 3306
      target_port = 3306
    }
  }
}


resource "kubernetes_stateful_set" "mysql" {
  metadata {
    name      = "mysql"
    namespace = kubernetes_namespace.app.metadata[0].name
  }

  spec {
    service_name = "mysql-service"
    replicas     = 1

    selector {
      match_labels = {
        app = "mysql"
      }
    }

    template {
      metadata {
        labels = {
          app = "mysql"
        }
      }

      spec {
        container {
          name  = "mysql"
          image = "mysql:8.0"

          port {
            container_port = 3306
          }

          env {
            name = "MYSQL_ROOT_PASSWORD"
            value_from {
              secret_key_ref {
                name = kubernetes_secret.mysql.metadata[0].name
                key  = "MYSQL_ROOT_PASSWORD"
              }
            }
          }

          env {
            name  = "MYSQL_DATABASE"
            value = var.db_name
          }

          volume_mount {
            name       = "mysql-data"
            mount_path = "/var/lib/mysql"
          }
        }
      }
    }

    volume_claim_template {
      metadata {
        name = "mysql-data"
      }

      spec {
        access_modes = ["ReadWriteOnce"]
        resources {
          requests = {
            storage = "1Gi"
          }
        }
      }
    }
  }
}


resource "kubernetes_service" "app" {
  metadata {
    name      = "transaction-infra-lab-service"
    namespace = kubernetes_namespace.app.metadata[0].name
  }

  spec {
    selector = {
      app = "transaction-infra-lab"
    }
    type = "NodePort"
    port {
      port        = 80
      target_port = 8080
      node_port   = 30001
    }
  }
}


resource "kubernetes_deployment" "app" {
  metadata {
    name      = "transaction-infra-lab"
    namespace = kubernetes_namespace.app.metadata[0].name
  }

  spec {
    replicas = var.replica_count

    selector {
      match_labels = {
        app = "transaction-infra-lab"
      }
    }

    template {
      metadata {
        labels = {
          app = "transaction-infra-lab"
        }
      }

      spec {
        init_container {
          name  = "wait-for-mysql"
          image = "busybox:1.36"
          command = ["sh", "-c", "until nc -z mysql-service 3306; do echo 'waiting for mysql...'; sleep 2; done; echo 'mysql is ready'"]
        }

        container {
          name              = "transaction-infra-lab"
          image             = var.app_image
          image_pull_policy = "IfNotPresent"

          port {
            container_port = 8080
          }

          env_from {
            config_map_ref {
              name = kubernetes_config_map.app.metadata[0].name
            }
          }

          env_from {
            secret_ref {
              name = kubernetes_secret.app.metadata[0].name
            }
          }

          liveness_probe {
            http_get {
              path = "/health"
              port = 8080
            }
            initial_delay_seconds = 10
            period_seconds        = 15
          }

          readiness_probe {
            http_get {
              path = "/health"
              port = 8080
            }
            initial_delay_seconds = 5
            period_seconds        = 10
          }
        }
      }
    }
  }
}

resource "kubernetes_ingress_v1" "app" {
  metadata {
    name      = "transaction-infra-lab-ingress"
    namespace = kubernetes_namespace.app.metadata[0].name
    annotations = {
      "nginx.ingress.kubernetes.io/rewrite-target" = "/"
    }
  }

  spec {
    ingress_class_name = "nginx"
    rule {
      http {
        path {
          path      = "/"
          path_type = "Prefix"
          backend {
            service {
              name = kubernetes_service.app.metadata[0].name
              port {
                number = 80
              }
            }
          }
        }
      }
    }
  }
}




