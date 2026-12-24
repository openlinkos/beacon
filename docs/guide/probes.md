# Probe locations

## Add a probe location {#add-a-location}

A probe location is a machine that runs checks for Beacon. With several, you can tell a service that is really down from a network problem in one place.

You need a machine that has Docker and can reach Beacon.

1. Open **Monitoring › Probe locations** and click **Add location**.

   ![The list of probe locations with their state and last check](/media/guide/probe-list-en.webp)

2. Enter an **ID**, such as `tokyo`, and a **Public name**, such as "Japan - Tokyo", then click **Add location**. The ID cannot be changed after you save. The public name is shown on your status pages.

3. The location's dialog opens next. Under **Probe token**, click **Issue token**. The command that appears is shown only once, so click **Copy** now.

   ![A location's dialog with the command to run on its machine](/media/guide/probe-add-en.webp)

4. Log in to the machine and run the command. After about a minute the list shows the location as **Reporting**.

The location connects out to Beacon, so the machine does not need any open ports.

## Choose where a monitor is checked from {#choose}

A monitor is checked from every location by default, Beacon's own server included. To use only some, edit the monitor and tick them under **From where**.

This is also how you monitor services inside a private network: put a location there and tick only that one.

## Stop using or remove a location {#remove}

If a location's machine goes offline, you do not need to do anything. Its status changes to **Not reporting** and its results no longer count.

To remove a location for good, open it from the list and click **Remove location**. If any monitor uses only this location, give it another one first. Then run this on the machine:

```bash
docker rm -f beacon-probe
```

If you do not want Beacon to run checks itself, open **Beacon** in the list, untick **Check from Beacon’s own server** and click **Save**.

## Next {#next}

- [Add a monitor](monitors.md)
- [Publish a status page](status-pages.md)
