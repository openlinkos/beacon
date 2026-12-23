# Probe locations

## Add a location {#add-a-location}

You need a machine with Docker that can reach Beacon.

1. Open **Monitoring › Probe locations** and press **Add location**.

   ![The list of probe locations with their state and last check](/media/guide/probe-list-en.webp)

2. Give an ID, such as `tokyo`, and a **Public name**, such as "Japan - Tokyo", and save. The public name appears on your status pages.

3. In the dialog that opens, press **Issue token** under **Probe token** and copy the command. It is shown once.

   ![A location's dialog with the command to run on its machine](/media/guide/probe-add-en.webp)

4. Run the command on that machine. Within a minute, the list says **Reporting**.

The location connects to Beacon, so the machine needs no open port.

## Choose where to check from {#choose}

A monitor uses every location, Beacon itself included. To use only some, tick them under **From where** on the monitor.

This also reaches services inside a private network: put a location there, and let the monitor use only that one.

## Stop using a location {#remove}

A location that stops sending results is **Not reporting**, and no longer counts in the verdict.

To remove one, open it and press **Remove location**. Then run this on its machine:

```bash
docker rm -f beacon-probe
```

To stop the checks Beacon makes itself, open **Beacon** in the list and untick **Check from Beacon’s own server**.

## Next {#next}

- [Monitors](monitors.md)
- [Status pages](status-pages.md)
