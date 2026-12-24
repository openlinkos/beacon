# Probe locations

## Add a probe location {#add-a-location}

Checks from a single place cannot tell a service that is down from a network problem at that place. A probe location is a machine that runs checks for Beacon. With a few in different regions, a service counts as down only when several of them see the failure.

You need a machine that has Docker and can reach Beacon.

1. Open **Monitoring › Probe locations** and click **Add location**.

   ![The list of probe locations with their state and last check](/media/guide/probe-list-en.webp)

2. Enter an **ID**, such as `tokyo`, and a **Public name**, such as "Japan - Tokyo", then click **Add location**. The ID cannot be changed later. The public name is shown on your status pages.

3. In the location's dialog, which opens next, click **Issue token** under **Probe token**. The command is shown only once, so click **Copy** now.

   ![A location's dialog with the command to run on its machine](/media/guide/probe-add-en.webp)

4. Run the command on the machine. After about a minute the list shows the location as **Reporting**, which means it is added.

The location connects out to Beacon, so the machine needs no open ports.

## Choose where a monitor is checked from {#choose}

By default a monitor is checked from every location, Beacon's own server included. To use only some of them, edit the monitor and tick them under **From where**.

To monitor a service inside a private network, put a location there and tick only that one.

## Stop using or remove a location {#remove}

When a location's machine shuts down or goes offline, you need not do anything. The location's status changes to **Not reporting** and its results no longer count towards the verdict.

A location you no longer use can be removed. First give any monitor that uses only this location another one. Then open the location from the list, click **Remove location**, and run this on its machine:

```bash
docker rm -f beacon-probe
```

If you do not want Beacon's own server to run checks, open **Beacon** in the list, untick **Check from Beacon’s own server** and click **Save**.

## Next {#next}

- [Add a monitor](monitors.md)
- [Publish a status page](status-pages.md)
