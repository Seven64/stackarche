# Quick start: from installation to a verified backup

**As of:** 2026-12-25, version 0.1.0. Takes about 10 minutes. Everything else is in the [user manual](USER-MANUAL.md). The pictures show the German
interface.

You install StackArche, back up your projects and restore one of them as a trial. Your running containers stay as they are. They only stand still
briefly while their data is read.

**You need:** a QNAP with Container Station and a place for the backups, most easily a USB disk connected to the NAS.

## 1. Install

In Container Station choose **Applications > Create**, enter `stackarche` as the name, paste the content of
[docker-compose.yml](../../docker-compose.yml) and create it. Then open `http://<IP of the NAS>:8787` in a browser.

## 2. Create your access

![Create access](../images/zugang.png)

“In English” switches the language. Choose a user name and a password with at least 10 characters. If more than 15 minutes have passed since the
start, restart the container once.

## 3. Create a target

![Welcome](../images/willkommen.png)

Choose **Set up a new backup**.

| Field | Entry |
|---|---|
| Type | USB disk |
| Name | `USB disk` |
| Folder on the NAS | `/share/external/<name of the disk>/stackarche` |
| Backup password | keep the suggestion |

File Station or `ls /share/external` by SSH shows the name of the disk. **Create target** checks the connection at once.

## 4. Keep the emergency sheet

![Emergency sheet](../images/notfallblatt.png)

Download it with your login password and print it or put it into your password manager. **Do not skip this:** if the NAS breaks, this sheet is the key
to your backups.

## 5. Create a job and back up

![New job](../images/aufgabe.png)

1. **Jobs > New job**, enter a name such as `Nightly backup`.
2. Choose **All projects** or **Only selected ones**. The suggested schedule is daily at 03:00.
3. **Save job**, then **Back up now**.

The run ends with **Successful**. The first run takes longest, later runs only store changes.

## 6. Trial restore

A backup is only good once it can be restored.

1. Under **Snapshots** choose **Restore** for a small project.
2. Choose **Next to it under a new name**, the original stays untouched.
3. **Show preview**, check it, **Restore**.

![Preview](../images/vorschau.png)

The copy now runs next to the original, Container Station shows its ports. You can delete it there afterwards.

## What next?

- Add a second target outside the NAS: [targets](USER-MANUAL.md#targets-where-backups-go)
- Read about the worst case before it happens: [emergency](EMERGENCY.md)
- Test thoroughly: [test on your own QNAP](QNAP-TEST.md)
