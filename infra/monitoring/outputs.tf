output "public_ip" {
  description = "The VM's fixed public IP: the address nginx.conf lets read /metrics, and the secret MONITORING_VM_HOST"
  value       = aws_eip.monitoring.public_ip
}

output "sslip_host" {
  description = "A public name for the VM that needs no DNS record: sslip.io answers with the IP in the name"
  value       = "${replace(aws_eip.monitoring.public_ip, ".", "-")}.sslip.io"
}

output "ssh_command" {
  description = "SSH into the VM"
  value       = "ssh -i ${trimsuffix(var.ssh_public_key_path, ".pub")} ubuntu@${aws_eip.monitoring.public_ip}"
}
