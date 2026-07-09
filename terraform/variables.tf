variable "db_user" {
  description = "MySQL root username"
  type        = string
  default     = "root"
}

variable "db_password" {
  description = "MySQL root password"
  type        = string
  default     = "root"
  sensitive   = true  # prevents the value from showing in terraform plan/apply output
}

variable "db_name" {
  description = "MySQL database name"
  type        = string
  default     = "transactions"
}

variable "app_image" {
  description = "Docker image for the app"
  type        = string
  default     = "ghcr.io/vilasgupta/transaction-infra-lab:latest"
}

variable "replica_count" {
  description = "Number of app pod replicas"
  type        = number
  default     = 1
}
