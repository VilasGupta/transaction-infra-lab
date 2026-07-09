output "app_service_name" {
  description = "Name of the Kubernetes service for the app"
  value       = kubernetes_service.app.metadata[0].name
}

output "mysql_service_name" {
  description = "Name of the MySQL headless service"
  value       = kubernetes_service.mysql.metadata[0].name
}
