output "public_ip_address" {
  description = "The server's public IP"
  value       = google_compute_address.server.address
}

output "private_ip_addresses" {
  description = "Internal IPs to use in the app's DATABASE_URL, nginx and prometheus.yml"
  value = merge(
    { server = google_compute_instance.server.network_interface[0].network_ip },
    { for name, vm in google_compute_instance.private : name => vm.network_interface[0].network_ip },
  )
}

output "ssh_command" {
  description = "SSH into each VM. monitoring and database go through the server with -J"
  value = merge(
    { server = "ssh ${var.admin_username}@${google_compute_address.server.address}" },
    {
      for name, vm in google_compute_instance.private :
      name => "ssh -J ${var.admin_username}@${google_compute_address.server.address} ${var.admin_username}@${vm.network_interface[0].network_ip}"
    },
  )
}
