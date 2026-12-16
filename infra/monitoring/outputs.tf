output "public_ip" {
  description = "The VM's fixed public IP: the address nginx.conf lets read /metrics, the DNS A record of the dashboard's name, and the secret MONITORING_VM_HOST"
  value       = aws_eip.monitoring.public_ip
}

output "ssh_command" {
  description = "SSH into the VM"
  value       = "ssh -i ${trimsuffix(var.ssh_public_key_path, ".pub")} ubuntu@${aws_eip.monitoring.public_ip}"
}
