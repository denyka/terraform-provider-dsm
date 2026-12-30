# Keep privkey.pem out of version control.
resource "dsm_certificate" "nas" {
  description    = "nas.example.com"
  certificate    = file("${path.module}/fullchain.pem")
  private_key_wo = file("${path.module}/privkey.pem")
}
