# RunNet | Deployment Guide

This guide explains how to build, configure, and deploy RunNet, the rec.run backend server.

Note: this guide assumes you have basic networking knowledge.

## Requirements

Before deploying RunNet, make sure you have:

- [Go](https://go.dev/dl/) installed.
- [Git](https://git-scm.com/install/) installed.
- A server or machine to host RunNet.
- A domain name with HTTPS configured.

## 1. Cloning the Repository

Clone the RunNet repository:
```
git clone https://code.recuni.org/rec.run/RunNet
cd RunNet
```
## 2. Configuration

RunNet uses ".json" configuration files located in the "static/" directory.

Before running the server, you should configure the following files.

Important: The examples below only show the configuration values you need to change. Do not replace the entire contents of your configuration files with these examples. Preserve the other existing settings.

**nameserver.json**

This is the most important configuration file.

It defines the nameserver settings aka how the client knows where every service lives.

Open "static/nameserver.json" and change "baseUrl" to your server's public URL.

HTTPS is required. Rec Room refuses HTTP connections.

Example:
```
"baseUrl": "https://ns.example.org",
```
Replace "ns.example.org" with your actual hostname.

The client never HTTP-caches responses from the hosts used by its services,
except for `Images`, `CDN` and `StringsCDN`. If `CDN` shares a hostname with
any other service (for example, the same host as `API`), the client disables
caching for avatar/quest asset bundle downloads and fails with
`Unable to load asset bundle from: ...`. Serve `CDN` from its own hostname
(pointing to the same server) and override it:
```
"overrides": {
  "CDN": "https://cdn.example.org/cdn"
},
```

**photon.example.json**

This file contains your Photon AppIDs.

Configure your Photon AppIDs here.

Note: Photon hosts and ports are configured in your client patch, not on the RunNet server.

After configuration, rename the file to:

```photon.json```

**voice.example.json**

This file contains the configuration for RunNet's Tachyon voice server.

You MUST use a raw IP address for "publicHost". Rec Room only accepts IP addresses here.

Example:
```
"publicHost": "127.0.0.1",
"udpPort": 5055
```
Change "publicHost" to the publicly reachable IP address of your Tachyon server.

You can change "udpPort" depending on your deployment.

After configuration, rename the file to:

```voice.json```

Voice chat is optional. You can leave "voice.example.json" untouched and skip configuring "voice.json" entirely if you don't intend to support voice chat. However, voice chat will not work without a properly configured Tachyon server.

**discord.example.json (Optional)**

This file is used to configure Discord webhooks.

It is completely optional and can be left unconfigured if you don't need Discord integration.

## 3. Building

Building RunNet is straightforward.

From the repository directory, run:
```
go build
```
Go will compile the server into an executable named "recrun" (or "recrun.exe" on Windows).

## 4. Deploying

Once the build is complete:

1. Create a directory for your deployment.
2. Copy the compiled "recrun" executable into it.
3. Copy the entire "static/" directory into it.
4. Make sure your configuration files are present and correctly named.

Your deployment directory should look something like this:
```
RunNet/
├── recrun
└── static/
    ├── nameserver.json
    ├── photon.json
    ├── voice.json (optional)
    └── ...
```
### Starting the Server

**Linux**

You may need to grant the executable permission to run:
```
chmod +x recrun
```
Start the server:
```
./recrun
```
**Windows**

Open PowerShell in your deployment directory and run:
```
.\recrun.exe
```
### Changing the Listening Port

By default, RunNet listens on port "8000".

You can change the listening port using the "PORT" environment variable.

**Linux:**
```
PORT=80 ./recrun
```
**Windows (PowerShell):**
```
$env:PORT = "80"
.\recrun.exe
```
Replace "80" with your desired port.

The environment variable only applies to the current terminal session. If you open a new PowerShell window, you will need to set it again.

## 5. You're Done!

RunNet should now be running on your server.

Make sure your domain, HTTPS configuration, Photon settings, and Tachyon configuration are all correct before connecting a patched Rec Room client.

Happy hosting!

p.s. if your gonna use RunNet for your own revival please give credit
