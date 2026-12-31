terraform {
  required_version = ">= 1.11"

  required_providers {
    dsm = {
      source  = "denyka/dsm"
      version = "~> 0.1.0"
    }
  }
}

# The password comes from the environment: DSM_PASSWORD.
provider "dsm" {
  host     = "https://nas.example.com:5001"
  username = "terraform"
}
