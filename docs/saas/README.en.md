# Build a SaaS from scratch

[简体中文](README.md) | English

This is chapter 11 of the [tutorial](../tutorial/README.en.md) and can be read on its own. It has seven chapters itself: "chapter N" here means one of these seven, and "chapter N of the tutorial" a chapter of the whole tutorial.

This tutorial starts from installing drugox and builds the backend of a mall used by many shops: a shop signs up with a mobile number, logs in, and manages its own goods and customers without seeing those of the others.

It uses the profile `saas`, where sign-up, login and goods are already written. You run it, understand it, add a module of your own, and finally move to MySQL and go live. If you can write Go you can start: no other tutorial comes first, and you need not know about multi-tenancy.

## What you build

```text
shop ──> sign up (gets a business database) ──> log in (gets a token) ──> manage goods and customers

shared database (one)          tenants, accounts, codes, and which business database each shop is in
business databases (several)   goods, customers; several shops share one, and every row says whose it is
```

These words come up again and again:

- **Tenant**: a shop is a tenant.
- **Shared database**: there is one for the whole platform. At login nobody knows yet which business database the shop is in, so tenants and accounts are kept here.
- **Business database**: there are several, all with the same tables. As shops come in and one is no longer enough, you add another.
- **Token**: a string you get when you log in. Every request carries it, and from it the server knows which shop is calling.

## Make sure it is the right start

`saas` suits a system where shops sign themselves up and several of them share a business database. For other cases start elsewhere:

| What you build | Where to start |
| --- | --- |
| A system for a single company, without tenants | An empty project, see [From a small project to a big one](../grow/README.en.md) |
| A database per tenant for the strongest separation, with tenants set up by hand | The profile `tenant-db`, see [chapter 6 of the tutorial](../tutorial/06-multitenancy.en.md) |

## Contents

| Chapter | What you do | Afterwards |
| --- | --- | --- |
| [1. Run the project](01-run.en.md) | Install, generate the project, create the tables, start it | A service that answers, without any shops |
| [2. Shops sign up](02-register.en.md) | Register the business databases, sign up three shops | A and B share a business database, C is in another |
| [3. Log in](03-login.en.md) | Log in, renew, log out, disable a shop | Only requests with a token get in |
| [4. Goods: each shop its own](04-goods.en.md) | Each shop adds goods, then looks for those of the others | Two shops in the same table do not see each other |
| [5. Add your own module: customers](05-module.en.md) | Generate a module and put it into the business databases | Your own module is separated by shop too |
| [6. Add a business database](06-database.en.md) | Add a third business database | New shops go to the new database |
| [7. Go live](07-ship.en.md) | Move to MySQL, replace the secret, run two instances | A program you can deploy, and a list of what is left to add |

## Before you start

- You need Go 1.27 or later, a C compiler, and curl 7.82 or later (for `--json`). The first six chapters need nothing else; chapter 7 needs Docker.
- Every chapter continues from the one before, so follow them in order.
- Open two terminals, both in the root of the project, `shop/`: **terminal 1** runs the service, and **terminal 2** runs the other commands. Later commands use variables set earlier, so keep using the same terminal 2.
- `...` in the output stands for parts left out.

Start with [chapter 1](01-run.en.md).

Previous: [Chapter 10 From a small project to a big one](../grow/README.en.md)
