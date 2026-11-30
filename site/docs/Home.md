# Documentation

<!-- description: EmailFilter documentation: install the self-hosted email validation API, configure it, call it from your apps and connect it to Postfix or Exim. -->

EmailFilter is a self-hosted email validation API. You send it an email address and it answers with a score from 0 to 100 and a verdict, `accepted` or `rejected`. These pages explain how to run it and how to use it.

## Getting started

- [Installation](Installation): run EmailFilter with Docker Compose in a few minutes.
- [Configuration](Configuration): every setting, with its default.
- [Updating](Updating): new releases, and moving from the Python version.

## Using the API

- [API reference](API): every endpoint, request and response.
- [Scoring](Scoring): how the score is calculated and how to change the weights.
- [How the checks work](Checks): what each check does, and what it cannot know.
- [Code examples](Examples): calling EmailFilter from PHP, Python, JavaScript, Go and the shell.
- [Domain lists](Lists): the disposable list, your whitelist and blacklist, and spam keywords.

## Mail servers

- [Postfix](Postfix): reject bad senders with the built-in policy service.
- [Proxmox Mail Gateway](Proxmox-Mail-Gateway): the same policy service through a PMG template.
- [Exim](Exim): check senders and recipients from Exim's ACLs and routers.

## Running it

- [Security](Security): API key, rate limits, network exposure and hardening.
- [Troubleshooting](Troubleshooting): what to do when a check always fails.
- [Development](Development): build, test and contribute.

Want to see it first? The [live demo](/#demo) runs the same code in your browser.
