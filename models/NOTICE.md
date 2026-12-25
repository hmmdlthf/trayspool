# Where models.json comes from

The receipt printers other than the generic ones, the TM-T82III and the TM-T88VI are taken from
[escpos-printer-db](https://github.com/receipt-print-hq/escpos-printer-db), licensed under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The data was reduced to what TraySpool
uses (line width, resolution, raster command, cutter), and a missing resolution was filled in from
the line width. A line of 640 dots, the full width of 80 mm paper, was cut to 576 so nothing
prints on the very edge. The TM-T82III and TM-T88VI come from Epson's technical references. The label
printers come from the makers' specification pages (Xprinter: a reseller's copy of the manual).

None of these has been tried on the real printer by this project.
