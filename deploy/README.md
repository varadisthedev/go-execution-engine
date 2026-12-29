# Automatic EC2 deployment

The deploy job runs on pushes to main after the existing CI jobs pass. It bundles the Linux amd64 engine and the runner image used in CI, uploads the bundle to S3, and installs it through AWS Systems Manager Run Command.

## GitHub setup

In the go-execution-engine repository, open **Settings → Secrets and variables → Actions → Variables**. Add these repository variables.

| Variable | Value |
| --- | --- |
| AWS_REGION | Region of the EC2 instance and S3 bucket |
| AWS_DEPLOY_ROLE_ARN | ARN of the IAM role GitHub assumes |
| AWS_EC2_INSTANCE_ID | Target compiler EC2 instance ID |
| AWS_DEPLOY_BUCKET | Name of the private S3 bucket used for deploy bundles |

GitHub exchanges its OIDC token for temporary AWS credentials. The workflow uses the built-in GitHub token for a read-only branch check. The compiler API key stays in the EC2 service environment and in its authorized backend callers.

## AWS setup

1. Create a private S3 bucket in the instance region and keep Block Public Access enabled. Use the default S3-managed encryption. A lifecycle rule on the compiler-releases/ prefix can expire old bundles.
2. Create an IAM OIDC provider for https://token.actions.githubusercontent.com with audience sts.amazonaws.com. Create a deployment role that trusts that provider and restricts the trust policy to the exact repository and main branch.

       "StringEquals": {
         "token.actions.githubusercontent.com:aud": "sts.amazonaws.com",
         "token.actions.githubusercontent.com:sub": "repo:varadisthedev/go-execution-engine:ref:refs/heads/main"
       }

   Use the exact GitHub owner and repository name if you deploy from a fork.
3. Grant the GitHub role s3:PutObject and s3:AbortMultipartUpload on the bucket's compiler-releases/* object prefix. Grant ssm:SendCommand on the AWS-RunShellScript document and the one target EC2 instance, and grant ssm:GetCommandInvocation for command status. Limit the role to the target region using aws:RequestedRegion.
4. The EC2 instance must show as managed and online in Systems Manager. Its instance profile needs the standard SSM managed-instance permissions and s3:GetObject on compiler-releases/*. Install AWS CLI, Docker, Bash, curl, and flock on the instance if they are missing.
5. This deployment expects the existing x86-64 Ubuntu setup with grovix-compiler.service executing /usr/local/bin/grovix-executor and serving health on 127.0.0.1:3000. The installer sets the runner image in a systemd drop-in for that service. It restores the previous binary and drop-in if startup or the local health check fails.

Restrict who can push to main. The deployment role can run commands as root on the selected compiler host through SSM.
