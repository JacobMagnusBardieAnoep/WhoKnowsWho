echo "============================================================================================"
echo "Update packages"
echo "============================================================================================"
sudo apt-get update && sudo apt-get install -y software-properties-common
echo "============================================================================================"
echo "Add 2 GB swap so the small VM does not run out of memory (OOM killer)"
echo "============================================================================================"
sudo fallocate -l 2G /swapfile
sudo chmod 600 /swapfile
sudo mkswap /swapfile
sudo swapon /swapfile
echo '/swapfile none swap sw 0 0' | sudo tee -a /etc/fstab
echo "============================================================================================"
echo "Install Docker with the Compose plugin and give user permission"
echo "============================================================================================"
sudo apt-get install -y docker.io docker-compose-v2
sudo usermod -aG docker $(whoami)
sudo systemctl restart docker