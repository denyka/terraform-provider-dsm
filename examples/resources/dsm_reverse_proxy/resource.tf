resource "dsm_reverse_proxy" "photos" {
  description = "photos"

  source = {
    protocol = "HTTPS"
    hostname = "photos.example.com"
    port     = 443
  }

  destination = {
    protocol = "HTTP"
    hostname = "localhost"
    port     = 2342
  }

  websocket = true
  hsts      = true
}
